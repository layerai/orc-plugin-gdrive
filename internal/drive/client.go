package drive

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Production endpoints of the Drive API v3.
const (
	APIURL    = "https://www.googleapis.com/drive/v3"
	UploadURL = "https://www.googleapis.com/upload/drive/v3"
)

// Credential is the name of the OAuth access token orc adds to Drive calls.
const Credential = "google"

const folderType = "application/vnd.google-apps.folder"

// Client publishes to a folder on Google Drive.
type Client struct {
	Do        Doer
	APIURL    string
	UploadURL string

	// Folder is the ID of the Drive folder publications go into.
	Folder string

	Log func(level, message string)
}

func (c *Client) log(level, format string, args ...any) {
	if c.Log != nil {
		c.Log(level, fmt.Sprintf(format, args...))
	}
}

// file is the part of a Drive file resource the plugin reads.
type file struct {
	ID          string `json:"id"`
	WebViewLink string `json:"webViewLink"`
}

// Publish uploads one deliverable instance into the folder: its one file
// under the creative name, or a folder of that name holding its files. The
// text it ships with becomes the description. A previous version goes to the
// trash once the new one is up.
func (c *Client) Publish(req Request) (*Published, error) {
	if c.Folder == "" {
		return nil, errorf(CodeInvalidInput, "the plugin's config has no folder: set it to the ID of the Drive folder to publish into")
	}
	if len(req.Files) == 0 {
		return nil, errorf(CodeInvalidInput, "%s has no files to publish", req.Deliverable)
	}

	description := describe(req)

	var pub *Published
	if len(req.Files) == 1 {
		f, err := c.upload(req.Files[0], fileName(req.Creative, 0, 1), c.Folder, description)
		if err != nil {
			return nil, err
		}
		pub = &Published{ExternalID: f.ID, URL: f.WebViewLink}
	} else {
		folder, err := c.createFolder(req.Creative, description)
		if err != nil {
			return nil, err
		}
		for i, stored := range req.Files {
			if _, err := c.upload(stored, fileName(req.Creative, i, len(req.Files)), folder.ID, ""); err != nil {
				// Nothing points at a half-uploaded folder: take it down so a
				// retry does not leave it behind.
				if terr := c.Trash(folder.ID); terr != nil {
					c.log("warn", "could not move the incomplete folder %s to the trash: %v", folder.ID, terr)
				}
				return nil, err
			}
		}
		pub = &Published{ExternalID: folder.ID, URL: folder.WebViewLink}
	}

	// The new version is out, so a failure here must not fail the publish:
	// orc would publish it again, and the old one would stay all the same.
	if req.Previous != nil && req.Previous.ExternalID != "" && req.Previous.ExternalID != pub.ExternalID {
		if err := c.Trash(req.Previous.ExternalID); err != nil {
			c.log("warn", "published %s, but could not move the previous version (%s) to the trash: %v", req.Creative, req.Previous.ExternalID, err)
		}
	}

	return pub, nil
}

// Trash moves a published file or folder to the trash, where it can still be
// restored. One that is gone already is not an error.
func (c *Client) Trash(id string) error {
	if id == "" {
		return nil
	}

	err := c.call(http.MethodPatch, c.APIURL+"/files/"+url.PathEscape(id)+"?supportsAllDrives=true&fields=id", map[string]bool{"trashed": true}, nil, "moving "+id+" to the trash")

	var e *Error
	if errors.As(err, &e) && e.Code == CodeNotFound {
		return nil
	}

	return err
}

func (c *Client) createFolder(name, description string) (*file, error) {
	meta := map[string]any{"name": name, "mimeType": folderType, "parents": []string{c.Folder}}
	if description != "" {
		meta["description"] = description
	}

	var f file
	if err := c.call(http.MethodPost, c.APIURL+"/files?supportsAllDrives=true&fields=id,webViewLink", meta, &f, "creating the folder "+name); err != nil {
		return nil, err
	}
	if f.ID == "" {
		return nil, errorf(CodeUnavailable, "creating the folder %s: Drive returned no ID", name)
	}
	if f.WebViewLink == "" {
		f.WebViewLink = "https://drive.google.com/drive/folders/" + f.ID
	}

	return &f, nil
}

// upload sends a stored file with a resumable upload: a session started
// with the file's metadata, then the content, which orc streams from its
// store without the plugin reading it.
func (c *Client) upload(stored File, name, parent, description string) (*file, error) {
	name += extension(stored.MediaType)
	doing := "uploading " + name

	meta := map[string]any{"name": name, "parents": []string{parent}}
	if description != "" {
		meta["description"] = description
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}

	mediaType := stored.MediaType
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}

	resp, err := c.Do(HTTPRequest{
		Method: http.MethodPost,
		URL:    c.UploadURL + "/files?uploadType=resumable&supportsAllDrives=true&fields=id,webViewLink",
		Headers: map[string]string{
			"Content-Type":            "application/json; charset=UTF-8",
			"X-Upload-Content-Type":   mediaType,
			"X-Upload-Content-Length": strconv.FormatInt(stored.Size, 10),
		},
		Body:       body,
		Credential: Credential,
	})
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return nil, apiError(doing, resp)
	}
	session := resp.Headers["location"]
	if session == "" {
		return nil, errorf(CodeUnavailable, "%s: Drive started no upload session", doing)
	}

	resp, err = c.Do(HTTPRequest{
		Method:     http.MethodPut,
		URL:        session,
		Headers:    map[string]string{"Content-Type": mediaType},
		BodyRef:    stored.Ref,
		Credential: Credential,
	})
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK && resp.Status != http.StatusCreated {
		return nil, apiError(doing, resp)
	}

	var f file
	if err := json.Unmarshal(resp.Body, &f); err != nil || f.ID == "" {
		return nil, errorf(CodeUnavailable, "%s: Drive returned no file: %s", doing, snippet(resp.Body))
	}
	if f.WebViewLink == "" {
		f.WebViewLink = "https://drive.google.com/file/d/" + f.ID + "/view"
	}

	return &f, nil
}

// call sends a JSON request to the Drive API and decodes a 2xx reply.
func (c *Client) call(method, rawURL string, in, out any, doing string) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}

	resp, err := c.Do(HTTPRequest{
		Method:     method,
		URL:        rawURL,
		Headers:    map[string]string{"Content-Type": "application/json; charset=UTF-8", "Accept": "application/json"},
		Body:       body,
		Credential: Credential,
	})
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return apiError(doing, resp)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return errorf(CodeUnavailable, "%s: reading Drive's reply: %v", doing, err)
	}

	return nil
}

// apiError turns a Drive error reply into an error orc understands.
func apiError(doing string, resp *HTTPResponse) *Error {
	var reply struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	message := snippet(resp.Body)
	var reasons []string
	if json.Unmarshal(resp.Body, &reply) == nil && reply.Error.Message != "" {
		message = reply.Error.Message
		for _, e := range reply.Error.Errors {
			reasons = append(reasons, e.Reason)
		}
	}
	if message == "" {
		message = http.StatusText(resp.Status)
	}

	e := errorf(CodeUnavailable, "%s: Drive returned %d: %s", doing, resp.Status, message)

	switch {
	case slices.Contains(reasons, "rateLimitExceeded"), slices.Contains(reasons, "userRateLimitExceeded"), resp.Status == http.StatusTooManyRequests:
		e.Code, e.Retryable = CodeRateLimited, true
		if seconds, err := strconv.Atoi(resp.Headers["retry-after"]); err == nil {
			e.RetryAfterMS = seconds * 1000
		}
	case slices.Contains(reasons, "storageQuotaExceeded"):
		e.Code = CodeTooLarge
	case resp.Status == http.StatusUnauthorized:
		e.Code = CodeUnauthorized
		e.Message += " (the access token in ORC_CREDENTIAL_GOOGLE is missing, expired or lacks the Drive scope)"
	case resp.Status == http.StatusForbidden:
		e.Code = CodeForbidden
	case resp.Status == http.StatusNotFound:
		e.Code = CodeNotFound
	case resp.Status == http.StatusBadRequest:
		e.Code = CodeInvalidInput
	case resp.Status >= 500:
		e.Retryable = true
	}

	return e
}

// describe is the description a publication carries: where it came from,
// and the text it ships with, by field.
func describe(req Request) string {
	var b strings.Builder
	b.WriteString(req.Creative)
	if req.Target != nil && req.Target.ID != "" {
		b.WriteString(" for " + req.Target.ID)
	}
	b.WriteString(", published by orc from " + req.Deliverable)

	fields := make([]string, 0, len(req.Text))
	for field := range req.Text {
		fields = append(fields, field)
	}
	slices.Sort(fields)
	if len(fields) > 0 {
		b.WriteString("\n")
	}
	for _, field := range fields {
		b.WriteString("\n" + field + ": " + req.Text[field])
	}

	return b.String()
}

// fileName names a published file after the creative, as orc's own export
// does, so it carries the name metrics come back by: ff_ua_video_v2, or
// ff_ua_video_v2_1 and on when there are several files.
func fileName(creative string, i, files int) string {
	switch {
	case creative == "":
		return strconv.Itoa(i + 1)
	case files == 1:
		return creative
	}

	return creative + "_" + strconv.Itoa(i+1)
}

func extension(mediaType string) string {
	switch mediaType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4":
		return ".m4a"
	case "audio/wave", "audio/wav":
		return ".wav"
	case "application/json":
		return ".json"
	}

	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		return exts[0]
	}

	return ".bin"
}
