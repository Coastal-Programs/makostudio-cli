package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	imageID   = "0a1b2c3d-0000-4000-8000-000000000001"
	videoID   = "0a1b2c3d-0000-4000-8000-000000000002"
	storedURL = "/api/files/ws1/general/abc.png"
)

func assetHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.routes = map[string]http.HandlerFunc{}
	t.Setenv("MAKO_TOKEN", tokenA)
	return h
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestAssetsList(t *testing.T) {
	h := assetHarness(t)
	var queries []string
	h.routes["GET /api/assets"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("cursor") == "" {
			reply(200, `{"data":[{"key":"image:1","kind":"image","source":"made","prompt":"a cat","somethingNew":7}],"nextCursor":"c2","hasMore":true,"counts":{"total":2}}`)(w, r)
			return
		}
		reply(200, `{"data":[{"key":"file:x","kind":"audio","source":"uploaded","name":"song.mp3"}],"nextCursor":null,"hasMore":false}`)(w, r)
	}
	out := h.mustRun("", "assets", "list", "--kind", "image", "--search", "a cat")
	if queries[0] != "kind=image&limit=48&q=a+cat" {
		t.Errorf("query %q", queries[0])
	}
	if !strings.Contains(out, `"somethingNew":7`) || !strings.Contains(out, `"nextCursor":"c2"`) || !strings.Contains(out, `"counts"`) {
		t.Errorf("one page: %s", out)
	}
	out = h.mustRun("", "assets", "list", "--all")
	if !strings.Contains(out, "image:1") || !strings.Contains(out, "file:x") || !strings.Contains(out, `"hasMore":false`) {
		t.Errorf("--all: %s", out)
	}
	out, errOut, err := h.run("", "assets", "list", "-o", "table")
	if err != nil || !strings.HasPrefix(out, "KEY") || !strings.Contains(out, "a cat") || !strings.Contains(errOut, "--cursor c2") {
		t.Errorf("table: %s\n%s\n%v", out, errOut, err)
	}
	// The server lists everything for a filter it doesn't know.
	calls := len(queries)
	for _, args := range [][]string{{"--kind", "vidoe"}, {"--source", "x"}, {"--sort", "x"}, {"--limit", "0"}, {"--limit", "101"}} {
		if _, _, err := h.run("", append([]string{"assets", "list"}, args...)...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if len(queries) != calls {
		t.Error("a bad filter was sent")
	}
}

func TestAssetsDownload(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token went to file storage")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = io.WriteString(w, "photo")
	}))
	defer storage.Close()
	h := assetHarness(t)
	h.routes["GET /api/media/images/"+imageID] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, storage.URL+"/x?signature=s", http.StatusFound)
	}
	h.routes["GET "+storedURL] = reply(200, "stored")
	h.routes["GET /api/media/videos/"+videoID] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "cut off")
	}
	dir := filepath.Join(t.TempDir(), "new")
	get := func(args ...string) (string, string, error) {
		return h.run("", append([]string{"assets", "download", "--out", dir}, args...)...)
	}
	if _, errOut, err := get("image:"+imageID, "file:"+storedURL, storedURL); err != nil {
		t.Fatal(errOut)
	}
	photo := filepath.Join(dir, "image-"+imageID+".jpg")
	for file, want := range map[string]string{photo: "photo", filepath.Join(dir, "abc.png"): "stored"} {
		if b, err := os.ReadFile(file); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v", file, b, err)
		}
	}

	if err := os.WriteFile(photo, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := get("image:" + imageID); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("existing file: %v", err)
	}
	if b, _ := os.ReadFile(photo); string(b) != "mine" {
		t.Error("an existing file was replaced without --force")
	}
	if _, errOut, err := get("--force", "image:"+imageID); err != nil {
		t.Error(errOut)
	}

	// The first item is reported even though the second fails, and no partial file stays.
	out, _, err := get("--force", "image:"+imageID, "video:"+videoID)
	if err == nil || !strings.Contains(out, imageID) {
		t.Errorf("out %s, err %v", out, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("files left: %v", left)
	}
}

func TestAssetKeysAreChecked(t *testing.T) {
	h := assetHarness(t)
	for _, bad := range []string{"", "image:1", "audio:" + imageID, "file:/api/files/ws1/../../cli/me", "/api/files/a/b/..", "/api/files/a/b/c?x=1", "https://evil.test/a.png", "/api/cli/me"} {
		for _, verb := range []string{"download", "delete", "restore"} {
			if _, _, err := h.run("", "assets", verb, bad); err == nil || !strings.Contains(err.Error(), "isn't an asset") {
				t.Errorf("%s %q: %v", verb, bad, err)
			}
		}
	}
}

func TestAssetsUpload(t *testing.T) {
	h := assetHarness(t)
	var names []string
	h.routes["POST /api/upload"] = func(w http.ResponseWriter, r *http.Request) {
		f, head, err := r.FormFile("files")
		if err != nil {
			t.Errorf("form: %v", err)
			w.WriteHeader(500)
			return
		}
		b, _ := io.ReadAll(f)
		if string(b) != "pixels" || head.Header.Get("Content-Type") != "image/png" || r.ContentLength <= 6 {
			t.Errorf("got %q as %q, length %d", b, head.Header.Get("Content-Type"), r.ContentLength)
		}
		// Go's parser takes any order, but Node 22 needs exactly this one.
		if got, want := head.Header.Get("Content-Disposition"), `form-data; name="files"; filename="`+head.Filename+`"`; got != want {
			t.Errorf("header %s\nwant %s", got, want)
		}
		names = append(names, head.Filename)
		if len(names) == 3 {
			reply(507, `{"error":"Storage is full","code":"STORAGE_LIMIT"}`)(w, r)
			return
		}
		reply(200, `{"urls":["`+storedURL+`"],"failed":[]}`)(w, r)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	odd, plain := write(`café "1".PNG`, "pixels"), write("b.png", "pixels")
	if out := h.mustRun("", "assets", "upload", odd); !strings.Contains(out, `"key":"file:`+storedURL+`"`) {
		t.Errorf("out %s", out)
	}
	if names[0] != `café %221%22.PNG` { // how browsers send a quote
		t.Errorf("name %q", names[0])
	}

	// The second of these fails: the first must still be reported.
	out, errOut, err := h.run("", "assets", "upload", plain, odd)
	if err == nil || !strings.Contains(out, "b.png") || !strings.Contains(errOut, "STORAGE_LIMIT") {
		t.Errorf("out %s, stderr %s, err %v", out, errOut, err)
	}

	// One bad file stops everything before anything is sent.
	big := write("big.mp4", "x")
	if err := os.Truncate(big, 201<<20); err != nil {
		t.Fatal(err)
	}
	sent := len(names)
	for name, bad := range map[string]string{"secret": write(".env", "KEY=1"), "empty": write("e.png", ""), "folder": dir, "missing": filepath.Join(dir, "no.png"), "too big": big} {
		if _, _, err := h.run("", "assets", "upload", plain, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if len(names) != sent {
		t.Error("something was sent although a file was bad")
	}
}

func TestAssetsDeleteAndRestore(t *testing.T) {
	h := assetHarness(t)
	var sent []string
	status := "deleted"
	h.routes["POST /api/assets/delete"] = func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = append(sent, string(b))
		reply(200, `{"results":[{"key":"image:`+imageID+`","status":"`+status+`","usedBy":[{"kind":"character","name":"Mia"}]}]}`)(w, r)
	}
	h.mustRun("", "assets", "delete", "image:"+imageID, "/api/media/images/"+imageID, "file:"+storedURL)
	if want := `{"items":[{"type":"image","id":"` + imageID + `"},{"type":"file","url":"` + storedURL + `"}]}`; sent[0] != want {
		t.Errorf("sent %s\nwant %s", sent[0], want)
	}
	status = "in_use"
	out, _, err := h.run("", "assets", "delete", "image:"+imageID)
	if err == nil || !strings.Contains(out, "Mia") {
		t.Errorf("an item still in use must fail and say why: %s, %v", out, err)
	}

	h.routes["POST /api/assets/restore"] = reply(200, `{"results":[{"key":"a","status":"restored"},{"key":"b","status":"not_deleted"}]}`)
	h.mustRun("", "assets", "restore", "image:"+imageID, "video:"+videoID)
	h.routes["POST /api/assets/restore"] = reply(404, `{"results":[],"error":"Not found. It may already have been permanently deleted."}`)
	if _, errOut, err := h.run("", "assets", "restore", "image:"+imageID); err == nil || !strings.Contains(errOut, "permanently deleted") {
		t.Errorf("stderr %s, err %v", errOut, err)
	}
}

func TestAssetsDeleteSplitsLongLists(t *testing.T) {
	h := assetHarness(t)
	var sizes []int
	h.routes["POST /api/assets/delete"] = func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Items []struct{ URL string } }
		_ = json.NewDecoder(r.Body).Decode(&body)
		sizes = append(sizes, len(body.Items))
		if len(sizes) == 2 {
			reply(500, `{"error":"Couldn't delete. Try again."}`)(w, r)
			return
		}
		reply(200, `{"results":[{"key":"first batch","status":"deleted"}]}`)(w, r)
	}
	args := []string{"assets", "delete"}
	for i := range 101 {
		args = append(args, "/api/files/ws1/general/"+strings.Repeat("a", i+1)+".png")
	}
	out, _, err := h.run("", args...)
	if len(sizes) != 2 || sizes[0] != 100 || sizes[1] != 1 {
		t.Errorf("sizes %v", sizes)
	}
	if err == nil || !strings.Contains(out, "first batch") {
		t.Errorf("a later failure must not hide what was deleted: %s, %v", out, err)
	}
}

func TestAssetsDeletedAndStorage(t *testing.T) {
	h := assetHarness(t)
	h.routes["GET /api/assets/deleted"] = reply(200, `{"data":[{"key":"video:v","kind":"video","source":"made","prompt":"p","deletedAt":"2026-12-20T00:00:00.000Z","daysLeft":null,"extra":1}],"truncated":false,"graceDays":7}`)
	h.routes["GET /api/workspaces/storage"] = reply(200, `{"usedBytes":5,"limitBytes":10,"level":"ok","byCategory":{"general":5}}`)
	if out := h.mustRun("", "assets", "deleted"); !strings.Contains(out, `"extra":1`) || !strings.Contains(out, `"graceDays":7`) {
		t.Errorf("deleted: %s", out)
	}
	if out := h.mustRun("", "assets", "deleted", "-o", "table"); !strings.Contains(out, "DAYSLEFT") {
		t.Errorf("deleted table: %s", out)
	}
	if out := h.mustRun("", "assets", "storage"); !strings.Contains(out, `"byCategory":{"general":5}`) {
		t.Errorf("storage: %s", out)
	}
}

func TestMissingServiceKeyIsNotATokenProblem(t *testing.T) {
	h := assetHarness(t)
	h.routes["GET /api/assets"] = reply(401, `{"error":"Add an Anthropic key in Settings.","code":"NO_API_KEY"}`)
	if _, errOut, err := h.run("", "assets", "list"); err == nil || strings.Contains(errOut, "token") || strings.Contains(errOut, "MAKO_TOKEN") {
		t.Errorf("stderr %s", errOut)
	}
}
