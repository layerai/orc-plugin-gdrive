package drive

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// fakeDrive answers the plugin's requests by method and URL, and records
// them.
type fakeDrive struct {
	routes   map[string]*HTTPResponse
	requests []HTTPRequest
}

func (f *fakeDrive) do(req HTTPRequest) (*HTTPResponse, error) {
	f.requests = append(f.requests, req)
	if resp, ok := f.routes[req.Method+" "+req.URL]; ok {
		return resp, nil
	}
	return &HTTPResponse{Status: http.StatusNotFound, Body: []byte(`{"error":{"code":404,"message":"File not found."}}`)}, nil
}

func reply(status int, body any) *HTTPResponse {
	data, _ := json.Marshal(body)
	return &HTTPResponse{Status: status, Body: data, Headers: map[string]string{}}
}

func session(location string) *HTTPResponse {
	return &HTTPResponse{Status: 200, Headers: map[string]string{"location": location}}
}

func client(f *fakeDrive) *Client {
	return &Client{Do: f.do, APIURL: APIURL, UploadURL: UploadURL, Folder: "root-folder"}
}

const (
	startUpload = "POST " + UploadURL + "/files?uploadType=resumable&supportsAllDrives=true&fields=id,webViewLink"
	newFolder   = "POST " + APIURL + "/files?supportsAllDrives=true&fields=id,webViewLink"
)

func trash(id string) string {
	return "PATCH " + APIURL + "/files/" + id + "?supportsAllDrives=true&fields=id"
}

func tile() Request {
	return Request{
		Deliverable: "deliverable.store_tile[gplay.feature,en]",
		Creative:    "ff_store_tile_gplay_en_v2",
		Version:     2,
		Target:      &Target{ID: "gplay.feature"},
		Refs:        []string{"sha256:aa"},
		Files:       []File{{Ref: "sha256:aa", Size: 1234, MediaType: "image/png"}},
		Text:        map[string]string{"headline": "Winter is here", "body": "Play now"},
	}
}

func TestPublishOneFileUploadsItUnderTheCreativeName(t *testing.T) {
	f := &fakeDrive{routes: map[string]*HTTPResponse{
		startUpload: session("https://www.googleapis.com/upload/drive/v3/files?upload_id=u1"),
		"PUT https://www.googleapis.com/upload/drive/v3/files?upload_id=u1": reply(200, map[string]string{"id": "file-1", "webViewLink": "https://drive.google.com/file/d/file-1/view"}),
		trash("old-file"): reply(200, map[string]string{"id": "old-file"}),
	}}

	req := tile()
	req.Previous = &Published{ExternalID: "old-file"}
	pub, err := client(f).Publish(req)
	if err != nil {
		t.Fatal(err)
	}
	if pub.ExternalID != "file-1" || pub.URL != "https://drive.google.com/file/d/file-1/view" {
		t.Errorf("published = %+v", pub)
	}
	if len(f.requests) != 3 {
		t.Fatalf("requests = %+v", f.requests)
	}

	start, put, old := f.requests[0], f.requests[1], f.requests[2]
	var meta map[string]any
	_ = json.Unmarshal(start.Body, &meta)
	if meta["name"] != "ff_store_tile_gplay_en_v2.png" || meta["parents"].([]any)[0] != "root-folder" {
		t.Errorf("metadata = %v", meta)
	}
	if want := "ff_store_tile_gplay_en_v2 for gplay.feature, published by orc from deliverable.store_tile[gplay.feature,en]\n\nbody: Play now\nheadline: Winter is here"; meta["description"] != want {
		t.Errorf("description = %q", meta["description"])
	}
	if start.Headers["X-Upload-Content-Type"] != "image/png" || start.Headers["X-Upload-Content-Length"] != "1234" || start.Credential != Credential {
		t.Errorf("upload session request = %+v", start)
	}

	// The content goes from orc's store, never through the plugin.
	if put.BodyRef != "sha256:aa" || put.Body != nil || put.Headers["Content-Type"] != "image/png" {
		t.Errorf("upload = %+v", put)
	}
	if string(old.Body) != `{"trashed":true}` {
		t.Errorf("the previous version was not trashed: %+v", old)
	}
}

func TestPublishSeveralFilesMakesAFolder(t *testing.T) {
	f := &fakeDrive{routes: map[string]*HTTPResponse{
		newFolder:   reply(200, map[string]string{"id": "folder-1"}),
		startUpload: session("https://www.googleapis.com/upload/drive/v3/files?upload_id=u1"),
		"PUT https://www.googleapis.com/upload/drive/v3/files?upload_id=u1": reply(200, map[string]string{"id": "file-1"}),
	}}

	req := tile()
	req.Files = append(req.Files, File{Ref: "sha256:bb", Size: 9, MediaType: "video/mp4"})
	pub, err := client(f).Publish(req)
	if err != nil {
		t.Fatal(err)
	}
	if pub.ExternalID != "folder-1" || pub.URL != "https://drive.google.com/drive/folders/folder-1" {
		t.Errorf("published = %+v", pub)
	}

	var names []string
	for _, r := range f.requests {
		var meta map[string]any
		_ = json.Unmarshal(r.Body, &meta)
		if r.Method == http.MethodPost {
			names = append(names, meta["name"].(string)+" in "+meta["parents"].([]any)[0].(string))
		}
	}
	want := "ff_store_tile_gplay_en_v2 in root-folder, ff_store_tile_gplay_en_v2_1.png in folder-1, ff_store_tile_gplay_en_v2_2.mp4 in folder-1"
	if got := strings.Join(names, ", "); got != want {
		t.Errorf("made %s, want %s", got, want)
	}
}

func TestAFailedUploadTrashesTheIncompleteFolder(t *testing.T) {
	f := &fakeDrive{routes: map[string]*HTTPResponse{
		newFolder:         reply(200, map[string]string{"id": "folder-1"}),
		startUpload:       reply(403, map[string]any{"error": map[string]any{"message": "The user's Drive storage quota has been exceeded.", "errors": []map[string]string{{"reason": "storageQuotaExceeded"}}}}),
		trash("folder-1"): reply(200, map[string]string{"id": "folder-1"}),
	}}

	req := tile()
	req.Files = append(req.Files, File{Ref: "sha256:bb", Size: 9, MediaType: "video/mp4"})
	_, err := client(f).Publish(req)

	var e *Error
	if !asDriveError(err, &e) || e.Code != CodeTooLarge || !strings.Contains(e.Message, "quota") {
		t.Fatalf("err = %v", err)
	}
	if last := f.requests[len(f.requests)-1]; last.Method != http.MethodPatch || !strings.Contains(last.URL, "/files/folder-1") {
		t.Errorf("the incomplete folder was not trashed: %+v", last)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		resp      *HTTPResponse
		code      string
		retryable bool
	}{
		{reply(401, map[string]any{"error": map[string]any{"message": "Invalid Credentials"}}), CodeUnauthorized, false},
		{reply(403, map[string]any{"error": map[string]any{"message": "slow down", "errors": []map[string]string{{"reason": "userRateLimitExceeded"}}}}), CodeRateLimited, true},
		{reply(404, map[string]any{"error": map[string]any{"message": "File not found: root-folder."}}), CodeNotFound, false},
		{reply(503, nil), CodeUnavailable, true},
	}
	for _, c := range cases {
		f := &fakeDrive{routes: map[string]*HTTPResponse{startUpload: c.resp}}
		_, err := client(f).Publish(tile())

		var e *Error
		if !asDriveError(err, &e) || e.Code != c.code || e.Retryable != c.retryable {
			t.Errorf("%d: err = %#v, want %s", c.resp.Status, err, c.code)
		}
	}
}

func TestTrashIgnoresWhatIsGone(t *testing.T) {
	f := &fakeDrive{routes: map[string]*HTTPResponse{}}
	if err := client(f).Trash("gone"); err != nil {
		t.Errorf("trashing a deleted file: %v", err)
	}
}

func TestPublishNeedsAFolder(t *testing.T) {
	c := client(&fakeDrive{})
	c.Folder = ""
	_, err := c.Publish(tile())

	var e *Error
	if !asDriveError(err, &e) || e.Code != CodeInvalidInput {
		t.Errorf("err = %v", err)
	}
}

func asDriveError(err error, target **Error) bool {
	e, ok := err.(*Error) //nolint:errorlint // the client returns its errors unwrapped
	*target = e
	return ok
}
