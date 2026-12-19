//go:build wasip1

// Command orc-plugin-gdrive is the ORC plugin for Google Drive. It publishes
// deliverables to a Drive folder with the Drive API, sending every request
// through orc, which enforces the hosts, adds the access token the user
// approved, and streams the files from its store.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
package main

import (
	"encoding/json"
	"errors"

	"github.com/layerai/orc/sdk"

	"github.com/layerai/orc-plugin-gdrive/internal/drive"
)

// Version is this plugin's version.
const Version = "0.1.0" // x-release-please-version

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:      "gdrive",
			Version:   Version,
			Types:     []string{"publisher"},
			Publisher: &sdk.PublisherInfo{Targets: []string{"*"}},
			Permissions: sdk.Permissions{
				Hosts: hosts,
				Credentials: []sdk.Credential{{
					Name:        drive.Credential,
					Description: "A Google OAuth access token with the Drive scope, such as from gcloud auth print-access-token",
				}},
			},
			Config: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"folder": map[string]any{"type": "string", "description": "The ID of the Drive folder to publish into, from its URL"},
				},
				"required": []string{"folder"},
			},
		},
		Publisher: publisher{},
	})
}

func main() {}

type publisher struct{}

func newClient() *drive.Client {
	apiURL, uploadURL := endpoints()
	folder, _ := sdk.Config("folder")
	return &drive.Client{Do: do, APIURL: apiURL, UploadURL: uploadURL, Folder: folder, Log: sdk.Log}
}

func (publisher) Publish(req sdk.PublishRequest) (*sdk.PublishSubmission, error) {
	var in drive.Request
	if err := convert(req, &in); err != nil {
		return nil, err
	}

	pub, err := newClient().Publish(in)
	if err != nil {
		return nil, toSDK(err)
	}

	return &sdk.PublishSubmission{Published: &sdk.Published{ExternalID: pub.ExternalID, URL: pub.URL}}, nil
}

// Poll is never called: a publication is done once its files are up.
func (publisher) Poll(job string) (*sdk.PublishStatus, error) {
	return nil, sdk.Errorf(sdk.CodeNotFound, "the Drive publisher has no job %s", job)
}

func (publisher) Retire(req sdk.RetireRequest) error {
	return toSDK(newClient().Trash(req.ExternalID))
}

// do sends a request through orc_http.
func do(req drive.HTTPRequest) (*drive.HTTPResponse, error) {
	resp, err := sdk.HTTP(sdk.HTTPRequest{
		Method: req.Method, URL: req.URL, Headers: req.Headers, Body: req.Body, BodyRef: req.BodyRef, Credential: req.Credential,
	})
	if err != nil {
		return nil, err
	}

	return &drive.HTTPResponse{Status: resp.Status, Headers: resp.Headers, Body: resp.Body}, nil
}

// convert copies an SDK value into the drive package's type of the same
// JSON form.
func convert(from, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, to); err != nil {
		return sdk.Errorf(sdk.CodeInternal, "reading the request: %v", err)
	}

	return nil
}

// toSDK keeps the code of a Drive error, and passes orc's own errors
// through.
func toSDK(err error) error {
	if err == nil {
		return nil
	}

	var e *drive.Error
	if errors.As(err, &e) {
		return &sdk.Error{Code: e.Code, Message: e.Message, Retryable: e.Retryable, RetryAfterMS: e.RetryAfterMS}
	}

	return err
}
