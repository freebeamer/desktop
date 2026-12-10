package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAccountAgainstRealServer signs in to a running FreeBeamer garage
// server and exercises what the desktop does with it. It only runs when
// pointed at one:
//
//	FREEBEAMER_DESKTOP_E2E_SERVER=http://127.0.0.1:18102
//	FREEBEAMER_DESKTOP_E2E_USERNAME, FREEBEAMER_DESKTOP_E2E_PASSWORD
//	FREEBEAMER_DESKTOP_E2E_BIN, FREEBEAMER_DESKTOP_E2E_DEFINITION (optional: upload an iteration)
func TestAccountAgainstRealServer(t *testing.T) {
	server := os.Getenv("FREEBEAMER_DESKTOP_E2E_SERVER")
	if server == "" {
		t.Skip("FREEBEAMER_DESKTOP_E2E_SERVER not set")
	}
	ctx := context.Background()
	a := NewAccount()
	a.path = filepath.Join(t.TempDir(), "account.json")
	result, err := a.SignIn(ctx, server, os.Getenv("FREEBEAMER_DESKTOP_E2E_USERNAME"), os.Getenv("FREEBEAMER_DESKTOP_E2E_PASSWORD"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Choices) > 0 {
		t.Fatalf("several garages: %+v", result.Choices)
	}
	st := result.Status
	t.Logf("signed in as %s (%s) at %s, garage %q, relay: %v", st.Username, st.Role, st.Server, st.GarageName, st.HasRelay)

	vehicles, err := a.Vehicles(ctx, "")
	if err != nil || len(vehicles) == 0 {
		t.Fatalf("vehicles: %d %v", len(vehicles), err)
	}
	t.Logf("%d vehicle(s); first: %s, %s %s", len(vehicles), vehicles[0].Label, vehicles[0].ECUFamily, vehicles[0].InstalledSoftware)
	if _, err := a.SelectVehicle(vehicles[0].ID); err != nil {
		t.Fatal(err)
	}

	if bin := os.Getenv("FREEBEAMER_DESKTOP_E2E_BIN"); bin != "" {
		it, err := a.UploadIteration(ctx, bin, os.Getenv("FREEBEAMER_DESKTOP_E2E_DEFINITION"), "desktop e2e")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("stored iteration %d (%s): %s; warnings %v", it.Number, it.Kind, it.ChecksumSummary, it.Warnings)
	}

	if st.HasRelay {
		services, _ := a.Services()
		live := NewLiveData()
		if err := live.ConnectWith(services.Relay, a.AccessToken, ""); err != nil {
			t.Fatal(err)
		}
		defer live.Disconnect()
		deadline := time.Now().Add(10 * time.Second)
		for live.Status().State != "connected" {
			if time.Now().After(deadline) {
				t.Fatalf("live feed with the account token: %+v", live.Status())
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Log("live feed connected with the account's access token")
		clients, err := live.ListClients(ctx, services.Relay, mustToken(t, a))
		if err != nil {
			t.Fatalf("relay clients with the account token: %v", err)
		}
		t.Logf("relay has %d paired client(s)", len(clients))
	}

	a.SignOut(ctx)
	if _, err := a.AccessToken(ctx); err != ErrSignedOut {
		t.Fatalf("after sign-out: %v", err)
	}
}

func mustToken(t *testing.T, a *Account) string {
	tok, err := a.AccessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
