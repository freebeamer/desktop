package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	garageA = "5a343888-66c3-44a1-8157-d412e5fe28d6"
	garageB = "0e9a1c42-4c1f-4f4e-9d61-4f2b8f1d6c11"
	carID   = "a39390a0-1cfc-4469-8048-07581887d9ca"
)

// fakeServer plays a whole garage server: discovery, auth, accounts,
// garage and vehicles on one httptest server.
type fakeServer struct {
	*httptest.Server
	mu          sync.Mutex
	garages     []string // the account's memberships
	exchanges   atomic.Int32
	logouts     atomic.Int32
	accessTTL   time.Duration
	sessionGone bool
	uploads     []map[string]string // form field -> file name or value
	uploadBytes map[string][]byte
	transfers   []string // "METHOD path body" of transfer calls
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{garages: []string{garageA}, accessTTL: 15 * time.Minute, uploadBytes: map[string][]byte{}}
	mux := http.NewServeMux()
	json200 := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, status int, code string, extra map[string]any) {
		body := map[string]any{"error": code}
		for k, v := range extra {
			body[k] = v
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("GET /.well-known/freebeamer", func(w http.ResponseWriter, r *http.Request) {
		base := f.URL
		json200(w, map[string]any{"freebeamer": 1, "services": map[string]string{
			"auth": base + "/auth", "accounts": base + "/accounts", "garage": base + "/garage", "vehicles": base + "/vehicles", "relay": base + "/relay"}})
	})
	mux.HandleFunc("POST /auth/v1/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Username, Password string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Username != "otto" || in.Password != "a-long-password-1" {
			fail(w, 401, "invalid username or password", nil)
			return
		}
		json200(w, map[string]any{"session_token": "session-1", "expires_at": time.Now().Add(24 * time.Hour)})
	})
	mux.HandleFunc("POST /auth/v1/logout", func(w http.ResponseWriter, r *http.Request) { f.logouts.Add(1) })
	bearer := func(r *http.Request) string { return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") }
	mux.HandleFunc("POST /accounts/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if bearer(r) != "session-1" || f.sessionGone {
			fail(w, 401, "invalid_session", nil)
			return
		}
		var in struct {
			GarageID string `json:"garage_id"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		chosen := ""
		switch {
		case in.GarageID != "":
			for _, g := range f.garages {
				if g == in.GarageID {
					chosen = g
				}
			}
			if chosen == "" {
				fail(w, 403, "not_a_member", nil)
				return
			}
		case len(f.garages) == 0:
			fail(w, 403, "no_garage", nil)
			return
		case len(f.garages) > 1:
			choices := []map[string]string{}
			for _, g := range f.garages {
				choices = append(choices, map[string]string{"garage_id": g, "role": "technician"})
			}
			fail(w, 409, "choose_garage", map[string]any{"garages": choices})
			return
		default:
			chosen = f.garages[0]
		}
		n := f.exchanges.Add(1)
		json200(w, map[string]any{"access_token": "access-" + chosen + "-" + string(rune('0'+n)), "expires_at": time.Now().Add(f.accessTTL),
			"garage_id": chosen, "role": "technician", "rights": []string{"vehicles.read", "maps.upload"}})
	})
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(bearer(r), "access-") {
			fail(w, 401, "unauthorized", nil)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /garage/v1/garage", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			json200(w, map[string]any{"name": "Sofia Tuning"})
		}
	})
	car := map[string]any{"id": carID, "label": "BMW 535i", "make": "BMW", "model": "535i", "year": 2013, "vin": "WBAFR7C5XDC123456",
		"engine": "N55", "installed_software": "75P9EJ0B", "ecu_model": map[string]any{"family": "MEVD17.2.6"}}
	mux.HandleFunc("GET /vehicles/v1/vehicles", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		list := []any{}
		if q := r.URL.Query().Get("q"); q == "" || strings.Contains("bmw 535i", strings.ToLower(q)) {
			list = append(list, car)
		}
		json200(w, map[string]any{"vehicles": list})
	})
	mux.HandleFunc("GET /vehicles/v1/vehicles/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.PathValue("id") != carID {
			fail(w, 404, "not_found", nil)
			return
		}
		json200(w, car)
	})
	transfer := map[string]any{"id": "t1", "direction": "out", "peer_server_url": "https://munich.example", "peer_garage_name": "Munich Motors",
		"vin": "WBA3A5C50CF256651", "status": "approved", "bundle_expires_at": time.Now().Add(-time.Hour), "created_at": time.Now().Add(-48 * time.Hour)}
	record := func(r *http.Request) string {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.transfers = append(f.transfers, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		f.mu.Unlock()
		return string(body)
	}
	mux.HandleFunc("/vehicles/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		body := record(r)
		if r.Method == http.MethodGet {
			json200(w, map[string]any{"transfers": []any{transfer}})
			return
		}
		if strings.Contains(body, "closed.example") {
			fail(w, 409, "transfers_disabled", map[string]any{"message": "vehicles: that garage doesn't accept transfer requests"})
			return
		}
		if strings.Contains(body, "down.example") {
			fail(w, 502, "peer_unreachable", map[string]any{"message": "could not reach the other garage's server"})
			return
		}
		w.WriteHeader(201)
		json200(w, map[string]any{"id": "t2", "direction": "out", "status": "sent", "peer_garage_name": "Varna Tuning", "created_at": time.Now()})
	})
	mux.HandleFunc("POST /vehicles/v1/transfers/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			record(r)
			json200(w, map[string]any{"id": r.PathValue("id"), "direction": "in", "status": map[string]string{"approve": "approved", "decline": "declined"}[r.PathValue("action")],
				"decision_delivered": true, "created_at": time.Now()})
		}
	})
	mux.HandleFunc("POST /vehicles/v1/vehicles/seed", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			record(r)
			w.WriteHeader(201)
			json200(w, car)
		}
	})
	mux.HandleFunc("POST /vehicles/v1/vehicles/{id}/iterations", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			fail(w, 400, "bad_request", nil)
			return
		}
		fields := map[string]string{}
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(part)
			if part.FileName() != "" {
				fields[part.FormName()] = part.FileName()
				f.mu.Lock()
				f.uploadBytes[part.FormName()] = data
				f.mu.Unlock()
			} else {
				fields[part.FormName()] = string(data)
			}
		}
		f.mu.Lock()
		f.uploads = append(f.uploads, fields)
		f.mu.Unlock()
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"number": 2, "kind": "tune", "checksum_summary": "11 of 11 checksum regions valid", "warnings": []string{}})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func testAccount(t *testing.T, dir string) *Account {
	a := NewAccount()
	a.path = filepath.Join(dir, "account.json")
	return a
}

func TestAccountSignInAndRestore(t *testing.T) {
	f := newFakeServer(t)
	dir := t.TempDir()
	ctx := context.Background()
	a := testAccount(t, dir)

	if _, err := a.SignIn(ctx, "not a url", "otto", "x", ""); err == nil {
		t.Fatal("bad address accepted")
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if _, err := a.SignIn(ctx, plain.URL, "otto", "a-long-password-1", ""); err == nil || !strings.Contains(err.Error(), "isn't a FreeBeamer") {
		t.Fatalf("non-FreeBeamer server: %v", err)
	}
	if _, err := a.SignIn(ctx, f.URL, "otto", "wrong", ""); err == nil || err.Error() != "wrong username or password" {
		t.Fatalf("wrong password: %v", err)
	}

	result, err := a.SignIn(ctx, f.URL+"/", " otto ", "a-long-password-1", "")
	if err != nil {
		t.Fatal(err)
	}
	st := result.Status
	if !st.SignedIn || st.Server != f.URL || st.Username != "otto" || st.GarageID != garageA || st.GarageName != "Sofia Tuning" || st.Role != "technician" || !st.HasRelay {
		t.Fatalf("status: %+v", st)
	}
	info, err := os.Stat(a.path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved sign-in: %v %v", info, err)
	}
	if data, _ := os.ReadFile(a.path); strings.Contains(string(data), "a-long-password-1") {
		t.Fatal("the password must never be saved")
	}

	// A restart restores without asking again.
	again := testAccount(t, dir)
	if st := again.Restore(); !st.SignedIn || st.GarageName != "Sofia Tuning" {
		t.Fatalf("restore: %+v", st)
	}
	if tok, err := again.AccessToken(ctx); err != nil || !strings.HasPrefix(tok, "access-"+garageA) {
		t.Fatalf("access after restore: %q %v", tok, err)
	}

	again.SignOut(ctx)
	if f.logouts.Load() != 1 {
		t.Fatalf("logouts: %d", f.logouts.Load())
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("sign-out must delete the saved session")
	}
	if st := testAccount(t, dir).Restore(); st.SignedIn {
		t.Fatal("restored after sign-out")
	}
	if _, err := again.AccessToken(ctx); err != ErrSignedOut {
		t.Fatalf("token after sign-out: %v", err)
	}
}

func TestAccountChoosesGarage(t *testing.T) {
	f := newFakeServer(t)
	f.garages = []string{garageA, garageB}
	ctx := context.Background()
	a := testAccount(t, t.TempDir())
	result, err := a.SignIn(ctx, f.URL, "otto", "a-long-password-1", "")
	if err != nil || result.Status.SignedIn || len(result.Choices) != 2 || result.Choices[1].GarageID != garageB {
		t.Fatalf("choices: %+v %v", result, err)
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("nothing is saved until a garage is chosen")
	}
	if f.logouts.Load() != 1 {
		t.Fatal("the unused session should be ended")
	}
	result, err = a.SignIn(ctx, f.URL, "otto", "a-long-password-1", garageB)
	if err != nil || result.Status.GarageID != garageB {
		t.Fatalf("chosen: %+v %v", result, err)
	}

	f.garages = nil
	if _, err := testAccount(t, t.TempDir()).SignIn(ctx, f.URL, "otto", "a-long-password-1", ""); err == nil || !strings.Contains(err.Error(), "isn't a member of any garage") {
		t.Fatalf("no garage: %v", err)
	}
}

func TestAccountRenewsAndExpires(t *testing.T) {
	f := newFakeServer(t)
	f.accessTTL = 30 * time.Second // inside the one-minute renewal margin
	ctx := context.Background()
	a := testAccount(t, t.TempDir())
	if _, err := a.SignIn(ctx, f.URL, "otto", "a-long-password-1", ""); err != nil {
		t.Fatal(err)
	}
	first := f.exchanges.Load()
	a.AccessToken(ctx)
	a.AccessToken(ctx)
	if f.exchanges.Load() != first+2 {
		t.Fatalf("short-lived tokens must be renewed: %d exchanges", f.exchanges.Load()-first)
	}
	f.accessTTL = 15 * time.Minute
	a.AccessToken(ctx)
	n := f.exchanges.Load()
	a.AccessToken(ctx)
	if f.exchanges.Load() != n {
		t.Fatal("a valid token must be reused")
	}

	// The session is revoked at auth: the next renewal signs out.
	f.mu.Lock()
	f.sessionGone = true
	f.mu.Unlock()
	a.access.expiresAt = time.Now()
	if _, err := a.AccessToken(ctx); err != ErrSessionExpired {
		t.Fatalf("revoked session: %v", err)
	}
	if a.Status().SignedIn {
		t.Fatal("still signed in after the session expired")
	}
}

func TestAccountVehiclesAndIteration(t *testing.T) {
	f := newFakeServer(t)
	ctx := context.Background()
	dir := t.TempDir()
	a := testAccount(t, dir)
	if _, err := a.Vehicles(ctx, ""); err != ErrSignedOut {
		t.Fatalf("signed out: %v", err)
	}
	a.SignIn(ctx, f.URL, "otto", "a-long-password-1", "")

	list, err := a.Vehicles(ctx, "535")
	if err != nil || len(list) != 1 || list[0].Label != "BMW 535i" || list[0].ECUFamily != "MEVD17.2.6" || list[0].InstalledSoftware != "75P9EJ0B" {
		t.Fatalf("vehicles: %+v %v", list, err)
	}
	if list, _ := a.Vehicles(ctx, "golf"); len(list) != 0 {
		t.Fatalf("search: %+v", list)
	}

	bin := filepath.Join(dir, "stage1.bin")
	xdf := filepath.Join(dir, "75P9EJ0B.xdf")
	os.WriteFile(bin, []byte("corrected image"), 0o600)
	os.WriteFile(xdf, []byte("<XDFFORMAT/>"), 0o600)
	if _, err := a.UploadIteration(ctx, bin, xdf, ""); err == nil {
		t.Fatal("upload without a selected vehicle")
	}
	if v, _ := a.SelectedVehicle(ctx); v != nil {
		t.Fatal("nothing selected yet")
	}
	if st, err := a.SelectVehicle(carID); err != nil || st.VehicleID != carID {
		t.Fatalf("select: %+v %v", st, err)
	}
	if v, err := a.SelectedVehicle(ctx); err != nil || v == nil || v.ID != carID {
		t.Fatalf("selected: %+v %v", v, err)
	}
	// The selection survives a restart.
	if st := testAccount(t, dir).Restore(); st.VehicleID != carID {
		t.Fatalf("selection after restart: %+v", st)
	}

	it, err := a.UploadIteration(ctx, bin, xdf, " stage 1, +0.3 bar ")
	if err != nil || it.Number != 2 || it.Kind != "tune" {
		t.Fatalf("upload: %+v %v", it, err)
	}
	got := f.uploads[0]
	if got["bin"] != "stage1.bin" || got["definition"] != "75P9EJ0B.xdf" || got["notes"] != "stage 1, +0.3 bar" || string(f.uploadBytes["bin"]) != "corrected image" {
		t.Fatalf("uploaded: %+v", got)
	}

	// A vehicle that's gone (archived away, or another garage) is forgotten.
	a.SelectVehicle("11111111-1111-1111-1111-111111111111")
	if v, err := a.SelectedVehicle(ctx); err != nil || v != nil || a.Status().VehicleID != "" {
		t.Fatalf("vanished vehicle: %+v %v", v, err)
	}
}

func TestAccountTransfers(t *testing.T) {
	f := newFakeServer(t)
	a := testAccount(t, t.TempDir())
	ctx := context.Background()
	if _, err := a.Transfers(ctx, "out"); err != ErrSignedOut {
		t.Fatalf("signed out: %v", err)
	}
	if _, err := a.SignIn(ctx, f.URL, "otto", "a-long-password-1", ""); err != nil {
		t.Fatal(err)
	}
	list, err := a.Transfers(ctx, "out")
	if err != nil || len(list) != 1 || list[0].PeerGarageName != "Munich Motors" || !list[0].BundleExpired {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := a.Transfers(ctx, "sideways"); err == nil {
		t.Fatal("bad direction accepted")
	}

	sent, err := a.RequestTransfer(ctx, " WBA3A5C50CF256651 ", "varna.example", " moved ")
	if err != nil || sent.Status != "sent" || sent.PeerGarageName != "Varna Tuning" {
		t.Fatalf("request: %+v %v", sent, err)
	}
	if got := f.transfers[len(f.transfers)-1]; !strings.Contains(got, `"source_server_url":"https://varna.example"`) || !strings.Contains(got, `"message":"moved"`) {
		t.Fatalf("request body: %s", got)
	}
	// The service's reasons are shown, without its prefix, including
	// those about the other garage's server.
	if _, err := a.RequestTransfer(ctx, "WBA3A5C50CF256651", "closed.example", ""); err == nil || err.Error() != "that garage doesn't accept transfer requests" {
		t.Fatalf("closed: %v", err)
	}
	if _, err := a.RequestTransfer(ctx, "WBA3A5C50CF256651", "down.example", ""); err == nil || err.Error() != "could not reach the other garage's server" {
		t.Fatalf("down: %v", err)
	}

	if _, err := a.ApproveTransfer(ctx, "t9", TransferScope{}); err == nil {
		t.Fatal("empty scope accepted")
	}
	if _, err := a.ApproveTransfer(ctx, "t9", TransferScope{Definitions: true}); err == nil {
		t.Fatal("definitions without maps accepted")
	}
	approved, err := a.ApproveTransfer(ctx, "t9", TransferScope{Maps: true, Readings: true})
	if err != nil || approved.Status != "approved" || approved.DecisionDelivered == nil || !*approved.DecisionDelivered {
		t.Fatalf("approve: %+v %v", approved, err)
	}
	if got := f.transfers[len(f.transfers)-1]; got != `POST /vehicles/v1/transfers/t9/approve {"scope":{"profile":false,"maps":true,"definitions":false,"readings":true}}` {
		t.Fatalf("approve call: %s", got)
	}
	if declined, err := a.DeclineTransfer(ctx, "t9"); err != nil || declined.Status != "declined" {
		t.Fatalf("decline: %+v %v", declined, err)
	}
	v, err := a.SeedTransfer(ctx, "t1")
	if err != nil || v.Label != "BMW 535i" || v.ECUFamily != "MEVD17.2.6" {
		t.Fatalf("seed: %+v %v", v, err)
	}
	if got := f.transfers[len(f.transfers)-1]; got != `POST /vehicles/v1/vehicles/seed {"transfer_id":"t1"}` {
		t.Fatalf("seed call: %s", got)
	}
}
