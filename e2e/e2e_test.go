// Package e2e runs the plugin inside orc against a fake of the Drive API:
// orc init, build and publish, then a change that publishes a new version,
// then a removal that retires what was published.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

const token = "ya29.e2e"

// fakeDrive is the Drive API v3 on 127.0.0.1: files made, uploaded and
// trashed.
type fakeDrive struct {
	mu sync.Mutex

	server *httptest.Server
	files  map[string]*driveFile
	order  []string
	auth   []string
}

type driveFile struct {
	Name        string   `json:"name"`
	Parents     []string `json:"parents"`
	MimeType    string   `json:"mimeType"`
	Description string   `json:"description"`

	uploadType string
	content    []byte
	trashed    bool
}

func newFake(t *testing.T) *fakeDrive {
	f := &fakeDrive{files: map[string]*driveFile{}}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("uploadType") != "resumable" {
			http.Error(w, "uploadType", http.StatusBadRequest)
			return
		}
		var meta driveFile
		_ = json.NewDecoder(r.Body).Decode(&meta)
		meta.uploadType = r.Header.Get("X-Upload-Content-Type")
		id := f.add(r, &meta)
		w.Header().Set("Location", f.server.URL+"/upload/drive/v3/files?uploadType=resumable&upload_id="+id)
	})
	mux.HandleFunc("PUT /upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		id := r.URL.Query().Get("upload_id")
		file := f.files[id]
		if file == nil || r.ContentLength != int64(len(body)) || r.Header.Get("Content-Type") != file.uploadType {
			http.Error(w, "unknown upload, no length or another type", http.StatusBadRequest)
			return
		}
		file.content = body
		writeJSON(w, map[string]string{"id": id, "webViewLink": "https://drive.google.com/file/d/" + id + "/view"})
	})
	mux.HandleFunc("POST /drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		var meta driveFile
		_ = json.NewDecoder(r.Body).Decode(&meta)
		id := f.add(r, &meta)
		writeJSON(w, map[string]string{"id": id})
	})
	mux.HandleFunc("PATCH /drive/v3/files/{id}", func(w http.ResponseWriter, r *http.Request) {
		var patch struct {
			Trashed bool `json:"trashed"`
		}
		_ = json.NewDecoder(r.Body).Decode(&patch)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		file := f.files[r.PathValue("id")]
		if file == nil {
			http.Error(w, `{"error":{"code":404,"message":"File not found."}}`, http.StatusNotFound)
			return
		}
		file.trashed = patch.Trashed
		writeJSON(w, map[string]string{"id": r.PathValue("id")})
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeDrive) add(r *http.Request, file *driveFile) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	id := fmt.Sprintf("id%d", len(f.order)+1)
	f.files[id] = file
	f.order = append(f.order, id)
	return id
}

// live lists the files not in the trash as "name in parent", sorted.
func (f *fakeDrive) live() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, id := range f.order {
		if file := f.files[id]; !file.trashed {
			out = append(out, file.Name+" in "+strings.Join(file.Parents, ","))
		}
	}
	slices.Sort(out)
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---- Project ----

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..")
}

func buildPlugin(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-tags", "orctest", "-buildmode=c-shared", "-o", filepath.Join(dir, "gdrive.wasm"), ".")
	cmd.Dir = repoRoot()
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the plugin: %v\n%s", err, out)
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// orc runs the orc CLI pinned in go.mod and returns its output and error.
func orc(args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"tool", "orc"}, args...)...)
	cmd.Dir = repoRoot()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func mustOrc(t *testing.T, args ...string) string {
	t.Helper()
	out, err := orc(args...)
	if err != nil {
		t.Fatalf("orc %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

const copyDoc = `version: orc/v1
kind: Copy
name: tagline
text: { en: The festival is here, de: Das Fest beginnt }
`

// project is a project whose tiles are built by orc's placeholder generator
// and conformed to a local target, which makes them real images, and
// published to Drive.
func project(t *testing.T, f *fakeDrive) string {
	t.Helper()
	t.Setenv("ORC_CACHE_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ORC_CREDENTIAL_GOOGLE", token)

	root := t.TempDir()
	buildPlugin(t, root)
	write(t, root, "project.yaml", fmt.Sprintf(`version: orc/v1
kind: Project
name: gdrive-e2e
plugins:
  gdrive: { path: gdrive.wasm, config: { folder: creatives, test_url: %q } }
routes:
  generate:
    "*": placeholder
  publish:
    "*": gdrive
locales: [en, de]
`, f.server.URL))
	write(t, root, "target.yaml", `version: orc-targets/v1
id: test.tile
network: test
placement: Tile
media: [image]
aspect_ratios: ["2:1"]
size: [64, 32]
text:
  headline: { hard: 30 }
`)
	write(t, root, "copy.yaml", copyDoc)
	write(t, root, "assets.yaml", `version: orc/v1
kind: Asset
name: key_art
recipe: image.key_art
prompt: the yeti at the festival gate
`)
	write(t, root, "deliverables.yaml", `version: orc/v1
kind: Deliverable
name: tile
from: asset.key_art
matrix:
  target: [test.tile]
  locale: project.locales
text: { headline: copy.tagline }
`)

	return root
}

func TestPublishToDrive(t *testing.T) {
	f := newFake(t)
	root := project(t, f)

	mustOrc(t, "init", "--yes", root)
	mustOrc(t, "build", "--yes", root)
	out := mustOrc(t, "publish", "--yes", root)
	if !strings.Contains(out, "Publish complete: 2 published") || !strings.Contains(out, "https://drive.google.com/file/d/") {
		t.Fatalf("publish output:\n%s", out)
	}

	want := []string{"tile_test_tile_de_v1.png in creatives", "tile_test_tile_en_v1.png in creatives"}
	if got := f.live(); strings.Join(got, "; ") != strings.Join(want, "; ") {
		t.Fatalf("live files = %v, want %v", got, want)
	}

	f.mu.Lock()
	for _, auth := range f.auth {
		if auth != "Bearer "+token {
			t.Errorf("request with Authorization %q", auth)
		}
	}
	de := f.files["id1"]
	if !bytes.HasPrefix(de.content, []byte("\x89PNG")) || de.uploadType != "image/png" || !strings.HasSuffix(de.Description, "headline: Das Fest beginnt") {
		t.Errorf("the German tile = %+v", de)
	}
	f.mu.Unlock()

	// New German copy publishes a new version of the German tile, and moves
	// the old one to the trash.
	write(t, root, "copy.yaml", strings.Replace(copyDoc, "Das Fest beginnt", "Das Fest ist da", 1))
	mustOrc(t, "build", "--yes", root)
	out = mustOrc(t, "publish", "--yes", root)
	if !strings.Contains(out, "0 published, 1 updated") {
		t.Fatalf("second publish:\n%s", out)
	}
	want = []string{"tile_test_tile_de_v2.png in creatives", "tile_test_tile_en_v1.png in creatives"}
	if got := f.live(); strings.Join(got, "; ") != strings.Join(want, "; ") {
		t.Fatalf("live files after the change = %v, want %v", got, want)
	}

	// Removing the deliverable retires both tiles.
	write(t, root, "deliverables.yaml", "# removed\n")
	out = mustOrc(t, "publish", "--yes", root)
	if !strings.Contains(out, "2 retired") {
		t.Fatalf("retiring publish:\n%s", out)
	}
	if got := f.live(); len(got) != 0 {
		t.Errorf("live files after retiring = %v", got)
	}
}
