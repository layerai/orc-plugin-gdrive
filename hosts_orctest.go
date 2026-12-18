//go:build wasip1 && orctest

package main

import (
	"github.com/layerai/orc/sdk"

	"github.com/layerai/orc-plugin-gdrive/internal/drive"
)

// hosts let the end-to-end tests point the plugin at a local fake of Drive.
// Only builds with -tags orctest have them.
var hosts = []string{"www.googleapis.com", "127.0.0.1"}

// endpoints read the fake's URL from the config, test_url, in test builds
// only.
func endpoints() (apiURL, uploadURL string) {
	if v, ok := sdk.Config("test_url"); ok && v != "" {
		return v + "/drive/v3", v + "/upload/drive/v3"
	}

	return drive.APIURL, drive.UploadURL
}
