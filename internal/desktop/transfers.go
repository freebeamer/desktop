package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TransferSummary is a vehicle history transfer as the transfers screen
// shows it. "in": another garage asked this one for a car's history;
// "out": this garage asked another. The VIN is personal data: shown to
// the signed-in garage member and never logged.
type TransferSummary struct {
	ID                string         `json:"id"`
	Direction         string         `json:"direction"`
	PeerServerURL     string         `json:"peerServerUrl"`
	PeerGarageName    string         `json:"peerGarageName"`
	VIN               string         `json:"vin"`
	Message           string         `json:"message"`
	RequesterName     string         `json:"requesterName"`
	Status            string         `json:"status"`
	VehicleID         string         `json:"vehicleId"`
	VehicleLabel      string         `json:"vehicleLabel"`
	Scope             *TransferScope `json:"scope,omitempty"`
	BundleExpiresAt   *time.Time     `json:"bundleExpiresAt,omitempty"`
	BundleExpired     bool           `json:"bundleExpired"`
	CreatedAt         time.Time      `json:"createdAt"`
	DecidedAt         *time.Time     `json:"decidedAt,omitempty"`
	DecisionDelivered *bool          `json:"decisionDelivered,omitempty"`
	SeededAt          *time.Time     `json:"seededAt,omitempty"`
}

// TransferScope is what an approval sends.
type TransferScope struct {
	Profile     bool `json:"profile"`
	Maps        bool `json:"maps"`
	Definitions bool `json:"definitions"`
	Readings    bool `json:"readings"`
}

type remoteTransfer struct {
	ID                string         `json:"id"`
	Direction         string         `json:"direction"`
	PeerServerURL     string         `json:"peer_server_url"`
	PeerGarageName    string         `json:"peer_garage_name"`
	VIN               string         `json:"vin"`
	Message           string         `json:"message"`
	RequesterName     string         `json:"requester_name"`
	Status            string         `json:"status"`
	VehicleID         string         `json:"vehicle_id"`
	VehicleLabel      string         `json:"vehicle_label"`
	Scope             *TransferScope `json:"scope"`
	BundleExpiresAt   *time.Time     `json:"bundle_expires_at"`
	CreatedAt         time.Time      `json:"created_at"`
	DecidedAt         *time.Time     `json:"decided_at"`
	DecisionDelivered *bool          `json:"decision_delivered"`
	SeededAt          *time.Time     `json:"seeded_at"`
}

func (t remoteTransfer) summary(now time.Time) TransferSummary {
	return TransferSummary{ID: t.ID, Direction: t.Direction, PeerServerURL: t.PeerServerURL, PeerGarageName: t.PeerGarageName,
		VIN: t.VIN, Message: t.Message, RequesterName: t.RequesterName, Status: t.Status, VehicleID: t.VehicleID,
		VehicleLabel: t.VehicleLabel, Scope: t.Scope, BundleExpiresAt: t.BundleExpiresAt,
		BundleExpired: t.Status == "approved" && t.BundleExpiresAt != nil && !now.Before(*t.BundleExpiresAt),
		CreatedAt:     t.CreatedAt, DecidedAt: t.DecidedAt, DecisionDelivered: t.DecisionDelivered, SeededAt: t.SeededAt}
}

// transferFriendly is friendly for transfer calls: the vehicles service
// explains failures at other garages' servers (502) in words worth
// showing, not just its own 4xx answers.
func transferFriendly(err error, fallback string) error {
	var se *serviceError
	if errors.As(err, &se) && se.message != "" && (se.status < 500 || se.status == http.StatusBadGateway || se.status == http.StatusGone) &&
		se.status != http.StatusForbidden {
		msg := se.message
		for _, prefix := range []string{"vehicles: ", "federation: "} {
			msg = strings.TrimPrefix(msg, prefix)
		}
		return errors.New(msg)
	}
	return friendly(err, fallback)
}

func (a *Account) transferCall(ctx context.Context, method, path string, in, out any) error {
	base, err := a.vehiclesURL()
	if err != nil {
		return err
	}
	access, err := a.AccessToken(ctx)
	if err != nil {
		return err
	}
	return a.do(ctx, method, base+path, access, in, out)
}

// Transfers lists the garage's received ("in") or sent ("out") transfers.
func (a *Account) Transfers(ctx context.Context, direction string) ([]TransferSummary, error) {
	if direction != "in" && direction != "out" {
		return nil, errors.New("direction must be in or out")
	}
	var resp struct {
		Transfers []remoteTransfer `json:"transfers"`
	}
	if err := a.transferCall(ctx, http.MethodGet, "/v1/transfers?direction="+url.QueryEscape(direction), nil, &resp); err != nil {
		return nil, transferFriendly(err, "could not load transfers")
	}
	now := time.Now()
	list := make([]TransferSummary, 0, len(resp.Transfers))
	for _, t := range resp.Transfers {
		list = append(list, t.summary(now))
	}
	return list, nil
}

// RequestTransfer asks another garage's server for a car's history.
// server may be typed without https://, like the sign-in address.
func (a *Account) RequestTransfer(ctx context.Context, vin, server, message string) (TransferSummary, error) {
	source, err := normalizeServer(server)
	if err != nil {
		return TransferSummary{}, errors.New("enter the other garage's server address, e.g. shop.example.com")
	}
	var t remoteTransfer
	err = a.transferCall(ctx, http.MethodPost, "/v1/transfers",
		map[string]string{"vin": strings.TrimSpace(vin), "source_server_url": source, "message": strings.TrimSpace(message)}, &t)
	if err != nil {
		return TransferSummary{}, transferFriendly(err, "could not send the request")
	}
	return t.summary(time.Now()), nil
}

// ApproveTransfer sends the history the scope allows to the garage that
// asked for it.
func (a *Account) ApproveTransfer(ctx context.Context, id string, scope TransferScope) (TransferSummary, error) {
	if scope == (TransferScope{}) {
		return TransferSummary{}, errors.New("choose what to send")
	}
	if scope.Definitions && !scope.Maps {
		return TransferSummary{}, errors.New("definition files are sent with the maps")
	}
	var t remoteTransfer
	if err := a.transferCall(ctx, http.MethodPost, "/v1/transfers/"+url.PathEscape(id)+"/approve", map[string]any{"scope": scope}, &t); err != nil {
		return TransferSummary{}, transferFriendly(err, "could not approve the request")
	}
	return t.summary(time.Now()), nil
}

func (a *Account) DeclineTransfer(ctx context.Context, id string) (TransferSummary, error) {
	var t remoteTransfer
	if err := a.transferCall(ctx, http.MethodPost, "/v1/transfers/"+url.PathEscape(id)+"/decline", map[string]any{}, &t); err != nil {
		return TransferSummary{}, transferFriendly(err, "could not decline the request")
	}
	return t.summary(time.Now()), nil
}

// SeedTransfer creates the vehicle from an approved history.
func (a *Account) SeedTransfer(ctx context.Context, id string) (VehicleSummary, error) {
	var v remoteVehicle
	if err := a.transferCall(ctx, http.MethodPost, "/v1/vehicles/seed", map[string]string{"transfer_id": id}, &v); err != nil {
		return VehicleSummary{}, transferFriendly(err, "could not create the vehicle")
	}
	return v.summary(), nil
}
