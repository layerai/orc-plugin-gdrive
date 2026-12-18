//go:build wasip1 && !orctest

package main

import "github.com/layerai/orc-plugin-gdrive/internal/drive"

// hosts are the hosts the plugin calls: the Drive API, which also takes the
// uploads.
var hosts = []string{"www.googleapis.com"}

// endpoints are the Drive API and its upload endpoint.
func endpoints() (apiURL, uploadURL string) {
	return drive.APIURL, drive.UploadURL
}
