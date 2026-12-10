package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// VehicleSummary is a registered vehicle as the picker shows it. The VIN
// is personal data: it is shown to the signed-in garage member and never
// logged.
type VehicleSummary struct {
	ID                string `json:"id"`
	Label             string `json:"label"`
	Make              string `json:"make"`
	Model             string `json:"model"`
	Year              *int   `json:"year,omitempty"`
	VIN               string `json:"vin"`
	Engine            string `json:"engine"`
	InstalledSoftware string `json:"installedSoftware"`
	ECUFamily         string `json:"ecuFamily"`
}

type remoteVehicle struct {
	ID                string `json:"id"`
	Label             string `json:"label"`
	Make              string `json:"make"`
	Model             string `json:"model"`
	Year              *int   `json:"year"`
	VIN               string `json:"vin"`
	Engine            string `json:"engine"`
	InstalledSoftware string `json:"installed_software"`
	ECUModel          struct {
		Family string `json:"family"`
	} `json:"ecu_model"`
}

func (v remoteVehicle) summary() VehicleSummary {
	return VehicleSummary{ID: v.ID, Label: v.Label, Make: v.Make, Model: v.Model, Year: v.Year, VIN: v.VIN,
		Engine: v.Engine, InstalledSoftware: v.InstalledSoftware, ECUFamily: v.ECUModel.Family}
}

// IterationSummary is a stored map iteration, as reported after a save.
type IterationSummary struct {
	Number          int      `json:"number"`
	Kind            string   `json:"kind"`
	ChecksumSummary string   `json:"checksumSummary"`
	Warnings        []string `json:"warnings"`
}

func (a *Account) vehiclesURL() (string, error) {
	services, err := a.Services()
	if err != nil {
		return "", err
	}
	if services.Vehicles == "" {
		return "", errors.New("this garage server has no vehicles service")
	}
	return services.Vehicles, nil
}

// Vehicles searches the garage's active vehicles (label, make, model, VIN).
func (a *Account) Vehicles(ctx context.Context, query string) ([]VehicleSummary, error) {
	base, err := a.vehiclesURL()
	if err != nil {
		return nil, err
	}
	access, err := a.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Vehicles []remoteVehicle `json:"vehicles"`
	}
	q := url.Values{"limit": {"100"}}
	if query = strings.TrimSpace(query); query != "" {
		q.Set("q", query)
	}
	if err := a.do(ctx, http.MethodGet, base+"/v1/vehicles?"+q.Encode(), access, nil, &resp); err != nil {
		return nil, friendly(err, "could not load vehicles")
	}
	out := make([]VehicleSummary, 0, len(resp.Vehicles))
	for _, v := range resp.Vehicles {
		out = append(out, v.summary())
	}
	return out, nil
}

// SelectedVehicle returns the remembered vehicle, or nil.
func (a *Account) SelectedVehicle(ctx context.Context) (*VehicleSummary, error) {
	id := a.Status().VehicleID
	if id == "" {
		return nil, nil
	}
	base, err := a.vehiclesURL()
	if err != nil {
		return nil, err
	}
	access, err := a.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	var v remoteVehicle
	err = a.do(ctx, http.MethodGet, base+"/v1/vehicles/"+url.PathEscape(id), access, nil, &v)
	var se *serviceError
	if errors.As(err, &se) && se.status == http.StatusNotFound {
		a.SelectVehicle("")
		return nil, nil
	}
	if err != nil {
		return nil, friendly(err, "could not load the vehicle")
	}
	s := v.summary()
	return &s, nil
}

// UploadIteration stores binPath (and the definition, if given) as the
// selected vehicle's next map iteration.
func (a *Account) UploadIteration(ctx context.Context, binPath, definitionPath, notes string) (IterationSummary, error) {
	vehicleID := a.Status().VehicleID
	if vehicleID == "" {
		return IterationSummary{}, errors.New("no vehicle selected")
	}
	base, err := a.vehiclesURL()
	if err != nil {
		return IterationSummary{}, err
	}
	access, err := a.AccessToken(ctx)
	if err != nil {
		return IterationSummary{}, err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := addFile(form, "bin", binPath); err != nil {
		return IterationSummary{}, err
	}
	if definitionPath != "" {
		if err := addFile(form, "definition", definitionPath); err != nil {
			return IterationSummary{}, err
		}
	}
	if notes = strings.TrimSpace(notes); notes != "" {
		form.WriteField("notes", notes)
	}
	if err := form.Close(); err != nil {
		return IterationSummary{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/vehicles/"+url.PathEscape(vehicleID)+"/iterations", &body)
	if err != nil {
		return IterationSummary{}, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	var resp struct {
		Number          int      `json:"number"`
		Kind            string   `json:"kind"`
		ChecksumSummary string   `json:"checksum_summary"`
		Warnings        []string `json:"warnings"`
	}
	if err := a.send(req, access, &resp); err != nil {
		return IterationSummary{}, friendly(err, "could not save the iteration")
	}
	return IterationSummary{Number: resp.Number, Kind: resp.Kind, ChecksumSummary: resp.ChecksumSummary, Warnings: resp.Warnings}, nil
}

func addFile(form *multipart.Writer, field, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("could not read %s", filepath.Base(path))
	}
	defer f.Close()
	w, err := form.CreateFormFile(field, filepath.Base(path))
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// friendly turns a service answer into a message for the technician.
func friendly(err error, fallback string) error {
	var se *serviceError
	switch {
	case errors.Is(err, ErrSignedOut), errors.Is(err, ErrSessionExpired):
		return err
	case errors.As(err, &se) && se.status == http.StatusForbidden:
		return errors.New("your role in this garage doesn't allow that")
	case errors.As(err, &se) && se.message != "" && se.status < 500:
		return errors.New(se.message)
	}
	return errors.New(fallback)
}
