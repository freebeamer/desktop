package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Account is the technician signed in to a FreeBeamer garage server: auth
// for identity, accounts for a short-lived garage access token, and the
// garage, vehicles and relay services it grants access to. The session
// token stays in the Go process and a private config file; the frontend
// only ever sees AccountStatus.
type Account struct {
	mu     sync.Mutex
	path   string
	client *http.Client
	cfg    accountConfig
	access accessToken
}

// Services are a garage server's public service URLs, from its
// /.well-known/freebeamer document.
type Services struct {
	Auth     string `json:"auth"`
	Accounts string `json:"accounts"`
	Garage   string `json:"garage"`
	Vehicles string `json:"vehicles"`
	Relay    string `json:"relay"`
}

type accountConfig struct {
	Server           string    `json:"server"`
	Services         Services  `json:"services"`
	Username         string    `json:"username"`
	SessionToken     string    `json:"session_token"`
	SessionExpiresAt time.Time `json:"session_expires_at"`
	GarageID         string    `json:"garage_id"`
	GarageName       string    `json:"garage_name"`
	VehicleID        string    `json:"vehicle_id,omitempty"`
}

type accessToken struct {
	raw       string
	expiresAt time.Time
	role      string
	rights    []string
}

// AccountStatus is what the frontend sees.
type AccountStatus struct {
	SignedIn   bool     `json:"signedIn"`
	Server     string   `json:"server"`
	Username   string   `json:"username"`
	GarageID   string   `json:"garageId"`
	GarageName string   `json:"garageName"`
	Role       string   `json:"role"`
	Rights     []string `json:"rights"`
	HasRelay   bool     `json:"hasRelay"`
	VehicleID  string   `json:"vehicleId"`
}

// GarageChoice is offered when an account belongs to several garages.
type GarageChoice struct {
	GarageID string `json:"garageId"`
	Role     string `json:"role"`
}

// SignInResult is either a signed-in status or, when the account belongs
// to several garages and none was given, the garages to choose from.
type SignInResult struct {
	Status  AccountStatus  `json:"status"`
	Choices []GarageChoice `json:"choices"`
}

var (
	ErrSignedOut      = errors.New("not signed in")
	ErrSessionExpired = errors.New("your sign-in has expired; sign in again")
)

func NewAccount() *Account { return &Account{client: &http.Client{Timeout: 20 * time.Second}} }

func (a *Account) configPath() (string, error) {
	if a.path != "" {
		return a.path, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "freebeamer", "account.json"), nil
}

// Restore loads a saved sign-in. An expired one is forgotten.
func (a *Account) Restore() AccountStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	path, err := a.configPath()
	if err != nil {
		return AccountStatus{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return AccountStatus{}
	}
	var cfg accountConfig
	if json.Unmarshal(data, &cfg) != nil || cfg.SessionToken == "" || time.Now().After(cfg.SessionExpiresAt) {
		os.Remove(path)
		return AccountStatus{}
	}
	a.cfg = cfg
	return a.statusLocked()
}

func (a *Account) Status() AccountStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

func (a *Account) statusLocked() AccountStatus {
	if a.cfg.SessionToken == "" {
		return AccountStatus{}
	}
	return AccountStatus{SignedIn: true, Server: a.cfg.Server, Username: a.cfg.Username, GarageID: a.cfg.GarageID,
		GarageName: a.cfg.GarageName, Role: a.access.role, Rights: a.access.rights, HasRelay: a.cfg.Services.Relay != "",
		VehicleID: a.cfg.VehicleID}
}

// Services returns the signed-in server's service URLs.
func (a *Account) Services() (Services, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.SessionToken == "" {
		return Services{}, ErrSignedOut
	}
	return a.cfg.Services, nil
}

// normalizeServer accepts "shop.example.com" or a full URL.
func normalizeServer(server string) (string, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server != "" && !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("enter your garage server's address, e.g. https://shop.example.com")
	}
	return server, nil
}

// SignIn discovers the server's services, signs in at auth, and
// exchanges the session at accounts. garageID may be empty; if the
// account belongs to several garages the result lists them instead and
// nothing is saved until SignIn is called again with one of them.
func (a *Account) SignIn(ctx context.Context, server, username, password, garageID string) (SignInResult, error) {
	server, err := normalizeServer(server)
	if err != nil {
		return SignInResult{}, err
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return SignInResult{}, errors.New("enter your username and password")
	}
	var doc struct {
		Version  int      `json:"freebeamer"`
		Services Services `json:"services"`
	}
	if err := a.do(ctx, http.MethodGet, server+"/.well-known/freebeamer", "", nil, &doc); err != nil || doc.Version != 1 {
		return SignInResult{}, errors.New("that address isn't a FreeBeamer garage server")
	}
	if doc.Services.Auth == "" || doc.Services.Accounts == "" {
		return SignInResult{}, errors.New("this garage server doesn't publish its sign-in services")
	}
	var login struct {
		SessionToken string    `json:"session_token"`
		ExpiresAt    time.Time `json:"expires_at"`
	}
	err = a.do(ctx, http.MethodPost, doc.Services.Auth+"/v1/login", "", map[string]string{"username": username, "password": password}, &login)
	var se *serviceError
	if errors.As(err, &se) && (se.status == http.StatusUnauthorized || se.status == http.StatusBadRequest) {
		return SignInResult{}, errors.New("wrong username or password")
	}
	if err != nil {
		return SignInResult{}, errors.New("could not reach the sign-in service")
	}
	cfg := accountConfig{Server: server, Services: doc.Services, Username: username, SessionToken: login.SessionToken, SessionExpiresAt: login.ExpiresAt, GarageID: garageID}
	access, choices, err := a.exchange(ctx, cfg)
	if err != nil {
		return SignInResult{}, err
	}
	if len(choices) > 0 {
		// Not saved: the session is abandoned until a garage is chosen.
		a.do(ctx, http.MethodPost, doc.Services.Auth+"/v1/logout", login.SessionToken, nil, nil)
		return SignInResult{Choices: choices}, nil
	}
	cfg.GarageID = access.garageID
	cfg.GarageName = a.garageName(ctx, cfg.Services, access.raw)

	a.mu.Lock()
	defer a.mu.Unlock()
	if old := a.cfg; old.SessionToken != "" && old.SessionToken != cfg.SessionToken {
		go a.do(context.Background(), http.MethodPost, old.Services.Auth+"/v1/logout", old.SessionToken, nil, nil)
	}
	if old := a.cfg; old.Server == cfg.Server && old.GarageID == cfg.GarageID {
		cfg.VehicleID = old.VehicleID
	}
	a.cfg, a.access = cfg, access.accessToken
	if err := a.saveLocked(); err != nil {
		return SignInResult{}, err
	}
	return SignInResult{Status: a.statusLocked()}, nil
}

// SignOut ends the session at auth (best effort) and forgets it.
func (a *Account) SignOut(ctx context.Context) {
	a.mu.Lock()
	cfg := a.cfg
	a.cfg, a.access = accountConfig{}, accessToken{}
	if path, err := a.configPath(); err == nil {
		os.Remove(path)
	}
	a.mu.Unlock()
	if cfg.SessionToken != "" {
		a.do(ctx, http.MethodPost, cfg.Services.Auth+"/v1/logout", cfg.SessionToken, nil, nil)
	}
}

// SelectVehicle remembers the vehicle the technician is working on.
func (a *Account) SelectVehicle(vehicleID string) (AccountStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.SessionToken == "" {
		return AccountStatus{}, ErrSignedOut
	}
	a.cfg.VehicleID = vehicleID
	if err := a.saveLocked(); err != nil {
		return AccountStatus{}, err
	}
	return a.statusLocked(), nil
}

// AccessToken returns a garage access token valid for at least another
// minute, exchanging the session for a new one when needed.
func (a *Account) AccessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	cfg, access := a.cfg, a.access
	a.mu.Unlock()
	if cfg.SessionToken == "" {
		return "", ErrSignedOut
	}
	if access.raw != "" && time.Until(access.expiresAt) > time.Minute {
		return access.raw, nil
	}
	if time.Now().After(cfg.SessionExpiresAt) {
		a.forget(cfg.SessionToken)
		return "", ErrSessionExpired
	}
	fresh, _, err := a.exchange(ctx, cfg)
	if errors.Is(err, ErrSessionExpired) {
		a.forget(cfg.SessionToken)
	}
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.SessionToken == cfg.SessionToken {
		a.access = fresh.accessToken
	}
	return fresh.raw, nil
}

func (a *Account) forget(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.SessionToken == session {
		a.cfg, a.access = accountConfig{}, accessToken{}
		if path, err := a.configPath(); err == nil {
			os.Remove(path)
		}
	}
}

type exchanged struct {
	accessToken
	garageID string
}

func (a *Account) exchange(ctx context.Context, cfg accountConfig) (exchanged, []GarageChoice, error) {
	body := map[string]string{}
	if cfg.GarageID != "" {
		body["garage_id"] = cfg.GarageID
	}
	var resp struct {
		AccessToken string    `json:"access_token"`
		ExpiresAt   time.Time `json:"expires_at"`
		GarageID    string    `json:"garage_id"`
		Role        string    `json:"role"`
		Rights      []string  `json:"rights"`
	}
	err := a.do(ctx, http.MethodPost, cfg.Services.Accounts+"/v1/tokens", cfg.SessionToken, body, &resp)
	var se *serviceError
	if errors.As(err, &se) {
		switch se.code {
		case "choose_garage":
			var raw struct {
				Garages []struct {
					GarageID string `json:"garage_id"`
					Role     string `json:"role"`
				} `json:"garages"`
			}
			json.Unmarshal(se.body, &raw)
			choices := make([]GarageChoice, 0, len(raw.Garages))
			for _, g := range raw.Garages {
				choices = append(choices, GarageChoice{GarageID: g.GarageID, Role: g.Role})
			}
			return exchanged{}, choices, nil
		case "no_garage":
			return exchanged{}, nil, errors.New("your account isn't a member of any garage yet; ask the garage's owner to add you")
		case "not_a_member":
			return exchanged{}, nil, errors.New("you are no longer a member of this garage")
		case "invalid_session":
			return exchanged{}, nil, ErrSessionExpired
		}
	}
	if err != nil {
		return exchanged{}, nil, errors.New("could not reach the accounts service")
	}
	return exchanged{accessToken: accessToken{raw: resp.AccessToken, expiresAt: resp.ExpiresAt, role: resp.Role, rights: resp.Rights}, garageID: resp.GarageID}, nil, nil
}

func (a *Account) garageName(ctx context.Context, services Services, access string) string {
	if services.Garage == "" {
		return ""
	}
	var g struct {
		Name string `json:"name"`
	}
	if a.do(ctx, http.MethodGet, services.Garage+"/v1/garage", access, nil, &g) != nil {
		return ""
	}
	return g.Name
}

func (a *Account) saveLocked() error {
	path, err := a.configPath()
	if err != nil {
		return errors.New("account settings unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("could not save your sign-in")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".account-*")
	if err != nil {
		return errors.New("could not save your sign-in")
	}
	defer os.Remove(file.Name())
	data, _ := json.Marshal(a.cfg)
	_, werr := file.Write(data)
	cerr := file.Close()
	if werr != nil || cerr != nil || os.Rename(file.Name(), path) != nil {
		return errors.New("could not save your sign-in")
	}
	return nil
}

// serviceError is a non-2xx answer from a FreeBeamer service.
type serviceError struct {
	status  int
	code    string
	message string
	body    []byte
}

func (e *serviceError) Error() string {
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("HTTP %d %s", e.status, e.code)
}

// do sends a JSON request (in may be nil) and decodes a JSON answer into
// out (may be nil). Non-2xx answers become *serviceError.
func (a *Account) do(ctx context.Context, method, target, bearer string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return a.send(req, bearer, out)
}

func (a *Account) send(req *http.Request, bearer string, out any) error {
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		se := &serviceError{status: resp.StatusCode, body: data}
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &e) == nil {
			se.code, se.message = e.Error, e.Message
		}
		return se
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
