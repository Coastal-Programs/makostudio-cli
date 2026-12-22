package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	samID  = "0a1b2c3d-0000-4000-8000-00000000000a"
	joID   = "0a1b2c3d-0000-4000-8000-00000000000b"
	goneID = "0a1b2c3d-0000-4000-8000-00000000000c"
	sam    = `{"id":"` + samID + `","name":"Sam","referenceImages":["/api/files/ws1/general/1.png","/api/files/ws1/general/2.png"],"sheetState":"draft","somethingNew":7}`
	jo     = `{"id":"` + joID + `","name":"Jo","referenceImages":["/api/files/ws1/general/3.png"],"sheetState":"none"}`
)

// recorder keeps every write as "METHOD path body".
type recorder struct {
	*harness
	writes []string
}

func newRecorder(t *testing.T) *recorder { return &recorder{harness: assetHarness(t)} }

func (r *recorder) on(route string, status int, body string) {
	r.routes[route] = func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			b, _ := io.ReadAll(req.Body)
			r.writes = append(r.writes, strings.TrimSpace(route+" "+string(b)))
		}
		reply(status, body)(w, req)
	}
}

// uploads answers with /api/files/ws1/general/up1.png, up2.png and so on.
func (r *recorder) uploads() *int {
	n := 0
	r.routes["POST /api/upload"] = func(w http.ResponseWriter, req *http.Request) {
		n++
		reply(200, fmt.Sprintf(`{"urls":["/api/files/ws1/general/up%d.png"],"failed":[]}`, n))(w, req)
	}
	return &n
}

func (r *recorder) wrote(want ...string) {
	r.t.Helper()
	if !slices.Equal(r.writes, want) {
		r.t.Errorf("sent:\n%s\nwant:\n%s", strings.Join(r.writes, "\n"), strings.Join(want, "\n"))
	}
	r.writes = nil
}

func (r *recorder) fails(want string, args ...string) {
	r.t.Helper()
	_, _, err := r.run("", args...)
	if err == nil || !strings.Contains(err.Error(), want) {
		r.t.Errorf("mako %v: got %v, want %q", args, err, want)
	}
}

func file(t *testing.T, name string) string {
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCharacterCreate(t *testing.T) {
	r := newRecorder(t)
	r.on("POST /api/characters", 201, sam)
	uploads := r.uploads()
	photo := file(t, "a.png")
	create := []string{"characters", "create", "--name", "Sam", "--photo", photo, "--photo", "image:" + imageID, "--photo", photo}

	r.fails("--confirm-face-rights", create...)
	r.fails("isn't an image", append(create, "--confirm-face-rights", "--photo", file(t, "a.mp3"))...)
	r.fails("web link", append(create, "--confirm-face-rights", "--photo", "https://x.test/a.png")...)
	r.fails("isn't an image", append(create, "--confirm-face-rights", "--photo", "video:"+videoID)...)
	r.wrote()
	if *uploads != 0 {
		t.Error("uploaded before everything was checked")
	}

	out := r.mustRun("", append(create, "--confirm-face-rights")...)
	r.wrote(`POST /api/characters {"name":"Sam","referenceImages":["/api/files/ws1/general/up1.png","/api/media/images/` + imageID + `"],"faceConsent":true}`)
	if *uploads != 1 || !strings.Contains(out, `"somethingNew":7`) {
		t.Errorf("%d uploads, out %s", *uploads, out)
	}

	// The photo is already uploaded when the save fails, so say how to reuse it.
	r.on("POST /api/characters", 400, `{"error":"Names can be up to 30 characters"}`)
	_, errOut, err := r.run("", append(create, "--confirm-face-rights")...)
	if err == nil || !strings.Contains(errOut, "file:/api/files/ws1/general/up2.png") {
		t.Errorf("err %v, stderr %s", err, errOut)
	}
}

func TestProductsNeedNoFaceConsent(t *testing.T) {
	r := newRecorder(t)
	r.on("POST /api/products", 201, jo)
	r.mustRun("", "products", "create", "--name", "Jo", "--photo", "file:"+storedURL)
	r.wrote(`POST /api/products {"name":"Jo","referenceImages":["` + storedURL + `"]}`)
	r.fails("unknown flag", "products", "create", "--name", "Jo", "--photo", storedURL, "--confirm-face-rights")
}

func TestCharacterUpdate(t *testing.T) {
	r := newRecorder(t)
	path := "PATCH /api/characters/" + samID
	r.on("GET /api/characters/"+samID, 200, sam)
	r.on(path, 200, sam)
	uploads := r.uploads()
	photo := file(t, "new.png")
	update := func(args ...string) []string { return append([]string{"characters", "update", samID}, args...) }

	r.fails("nothing to change", update()...)
	r.fails("--name can't be empty", update("--name", " ")...)
	r.fails("--confirm-face-rights", update("--add-photo", photo)...)
	r.fails("isn't one of its photos", update("--remove-photo", storedURL)...)
	r.fails("cover must be one", update("--cover", "/api/files/ws1/general/1.png", "--remove-photo", "/api/files/ws1/general/1.png")...)
	r.fails("at least one photo", update("--remove-photo", "/api/files/ws1/general/1.png", "--remove-photo", "/api/files/ws1/general/2.png")...)
	many := update("--confirm-face-rights")
	for range 13 {
		many = append(many, "--add-photo", photo)
	}
	r.fails("up to 14", many...)
	r.wrote()
	if *uploads != 0 {
		t.Error("uploaded before everything was checked")
	}

	r.mustRun("", update("--name", "Samuel")...)
	r.mustRun("", update("--remove-photo", "file:/api/files/ws1/general/1.png", "--add-photo", photo, "--cover", photo, "--confirm-face-rights")...)
	r.mustRun("", update("--cover", "/api/files/ws1/general/2.png")...)
	r.wrote(
		path+` {"name":"Samuel"}`,
		path+` {"referenceImages":["/api/files/ws1/general/2.png","/api/files/ws1/general/up1.png"],"thumbnailUrl":"/api/files/ws1/general/up1.png","faceConsent":true}`,
		path+` {"thumbnailUrl":"/api/files/ws1/general/2.png"}`,
	)
}

func TestEntityDeleteAsksFirst(t *testing.T) {
	r := newRecorder(t)
	r.on("GET /api/characters/"+samID, 200, sam)
	r.on("GET /api/characters/"+joID, 200, jo)
	r.on("GET /api/characters/"+goneID, 404, `{"error":"Character not found"}`)
	for _, id := range []string{samID, joID, goneID} {
		r.on("DELETE /api/characters/"+id, 200, `{"success":true}`)
	}
	r.fails("--yes", "characters", "delete", samID)
	// One wrong ID stops all of them.
	r.fails("not found", "characters", "delete", "--yes", samID, goneID)
	r.tty = true
	for _, answer := range []string{"n\n", "\n", "", "yep\n"} {
		if _, errOut, err := r.run(answer, "characters", "delete", samID); err == nil || !strings.Contains(errOut, `"Sam\"?`) && !strings.Contains(errOut, `"Sam"?`) {
			t.Errorf("answer %q: err %v, stderr %s", answer, err, errOut)
		}
	}
	r.wrote()
	out := r.mustRun("Y\n", "characters", "delete", samID, joID, samID)
	r.wrote("DELETE /api/characters/"+samID, "DELETE /api/characters/"+joID)
	if !strings.Contains(out, `"name":"Jo","deleted":true`) {
		t.Errorf("out %s", out)
	}
}

func TestIDsAreChecked(t *testing.T) {
	r := newRecorder(t)
	r.on("GET /api/quotes", 200, `{"data":[]}`)
	r.on("GET /api/prompts", 200, `{"data":[],"nextCursor":null,"hasMore":false}`)
	for _, bad := range []string{"", "..", "Sam", samID + "/voice", samID + "?x=1", "../assets/delete"} {
		for _, args := range [][]string{
			{"characters", "get", bad}, {"products", "delete", "-y", bad}, {"characters", "made-with", bad},
			{"products", "sheet", "approve", bad}, {"characters", "voice", "remove", bad}, {"quotes", "update", bad, "hi"},
			{"quotes", "delete", "-y", bad}, {"prompts", "delete", "-y", bad}, {"prompts", "rename", bad, "hi"},
		} {
			if _, _, err := r.run("", args...); err == nil || !strings.Contains(err.Error(), "isn't an ID") && !strings.Contains(err.Error(), "has this ID") {
				t.Errorf("%v: %v", args, err)
			}
		}
	}
}

func TestEntityListAndMadeWith(t *testing.T) {
	r := newRecorder(t)
	r.on("GET /api/characters", 200, "["+sam+","+jo+"]")
	r.on("GET /api/characters/"+samID+"/made-with", 200, `{"items":[{"type":"image","id":"`+imageID+`","url":"/x","prompt":"a cat"}]}`)
	if out := r.mustRun("", "characters", "list"); !strings.Contains(out, `"somethingNew":7`) {
		t.Errorf("list: %s", out)
	}
	if out := r.mustRun("", "characters", "list", "-o", "csv"); !strings.Contains(out, samID+",Sam,2,draft,") {
		t.Errorf("csv: %s", out)
	}
	if out := r.mustRun("", "characters", "made-with", samID, "-o", "csv"); !strings.Contains(out, "image:"+imageID+",a cat") {
		t.Errorf("made-with: %s", out)
	}
}

func TestSheetReview(t *testing.T) {
	r := newRecorder(t)
	path := "/api/characters/" + samID
	r.on("GET "+path, 200, sam)
	r.on("GET /api/characters/"+joID, 200, jo)
	r.on("PATCH "+path+"/sheet", 200, `{"sheetState":"approved","sheetUrl":"/x","sheetSpec":null}`)
	r.on("DELETE "+path+"/sheet", 200, `{"success":true}`)
	r.fails("details", "characters", "sheet", "edit", samID)
	r.fails("no reference sheet", "characters", "sheet", "delete", "-y", joID)
	r.fails("--yes", "characters", "sheet", "delete", samID)
	r.mustRun("", "characters", "sheet", "approve", samID)
	r.mustRun("Red hat\nBlue coat\n", "characters", "sheet", "edit", samID, "--details", "-")
	r.mustRun("", "characters", "sheet", "edit", samID, "--details", "")
	r.mustRun("", "characters", "sheet", "delete", "-y", samID)
	r.wrote(
		"PATCH "+path+`/sheet {"action":"approve"}`,
		"PATCH "+path+`/sheet {"action":"save","sheetSpec":"Red hat\nBlue coat"}`,
		"PATCH "+path+`/sheet {"action":"save","sheetSpec":""}`,
		"DELETE "+path+"/sheet",
	)
}

func TestCharacterVoice(t *testing.T) {
	r := newRecorder(t)
	path := "/api/characters/" + samID
	r.on("GET "+path, 200, sam)
	r.on("GET /api/characters/"+goneID, 404, `{"error":"Character not found"}`)
	r.on("PUT "+path+"/voice", 200, `{"id":"`+samID+`","voiceSampleUrl":"/x"}`)
	r.on("DELETE "+path+"/voice", 200, `{"success":true}`)
	uploads := r.uploads()
	audio := file(t, "me.mp3")
	r.fails("--confirm-voice-rights", "characters", "voice", "set", samID, audio)
	r.fails("isn't an audio file", "characters", "voice", "set", samID, file(t, "me.png"), "--confirm-voice-rights")
	r.fails("not found", "characters", "voice", "set", goneID, audio, "--confirm-voice-rights")
	if *uploads != 0 {
		t.Error("uploaded before everything was checked")
	}
	r.mustRun("", "characters", "voice", "set", samID, audio, "--confirm-voice-rights")
	r.mustRun("", "characters", "voice", "remove", samID)
	r.wrote(
		"PUT "+path+`/voice {"voiceSampleUrl":"/api/files/ws1/general/up1.png","voiceSampleName":"me.mp3","voiceConsent":true}`,
		"DELETE "+path+"/voice",
	)
	r.fails("unknown command", "products", "voice")
}

func TestProductImport(t *testing.T) {
	r := newRecorder(t)
	const link = "https://shop.test/hat"
	photos := make([]string, 6)
	for i := range photos {
		photos[i] = fmt.Sprintf(`{"url":"https://cdn.test/%d.jpg","width":9,"height":9,"thumb":"data:image/avif;base64,AAAA"}`, i)
	}
	r.on("POST /api/product-links/preview", 200, `{"sourceUrl":"https://shop.test/hat?v=1","name":"Hat","description":"Warm","brand":null,"price":{"amount":5,"currency":"AUD"},"photos":[`+
		strings.Join(photos, ",")+`],"logo":{"url":"https://cdn.test/logo.png","thumb":"data:x"},"colours":["#ff0000"]}`)
	r.on("POST /api/product-links/import", 201, `{"productId":"`+joID+`","workflowId":null,"failedPhotos":["https://cdn.test/0.jpg"],"copy":null}`)
	preview := `POST /api/product-links/preview {"url":"` + link + `"}`

	if out := r.mustRun("", "products", "preview", link); strings.Contains(out, "data:") || !strings.Contains(out, `"currency":"AUD"`) {
		t.Errorf("preview: %s", out)
	}
	r.wrote(preview)

	r.fails("--confirm-product-rights", "products", "import", link, "--yes")
	r.fails("Claude key", "products", "import", link, "--confirm-product-rights", "--workflow")
	r.wrote()

	_, errOut, err := r.run("", "products", "import", link, "--confirm-product-rights")
	if err != nil || !strings.Contains(errOut, "1 of 4 photos") {
		t.Errorf("err %v, stderr %s", err, errOut)
	}
	r.wrote(preview, `POST /api/product-links/import {"url":"https://shop.test/hat?v=1","name":"Hat","description":"Warm",`+
		`"photoUrls":["https://cdn.test/0.jpg","https://cdn.test/1.jpg","https://cdn.test/2.jpg","https://cdn.test/3.jpg"],`+
		`"logoUrl":"https://cdn.test/logo.png","colours":["#ff0000"],"rightsConfirmed":true,"makeWorkflow":false}`)

	r.mustRun("", "products", "import", link, "--confirm-product-rights", "--workflow", "--yes", "--no-logo",
		"--name", "Cap", "--description", "", "--photo", "https://cdn.test/5.jpg")
	r.wrote(preview, `POST /api/product-links/import {"url":"https://shop.test/hat?v=1","name":"Cap",`+
		`"photoUrls":["https://cdn.test/5.jpg"],"colours":["#ff0000"],"rightsConfirmed":true,"makeWorkflow":true}`)
}

func TestPrompts(t *testing.T) {
	r := newRecorder(t)
	r.routes["GET /api/prompts"] = func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("cursor") == "" {
			reply(200, `{"data":[{"id":"`+samID+`","title":"One","prompt":"a cat"}],"nextCursor":"`+samID+`","hasMore":true}`)(w, req)
			return
		}
		reply(200, `{"data":[{"id":"`+joID+`","title":"Two","prompt":"a dog"}],"nextCursor":null,"hasMore":false}`)(w, req)
	}
	r.on("POST /api/prompts", 201, `{"id":"`+samID+`","title":"T"}`)
	r.on("PATCH /api/prompts/"+joID, 200, `{"success":true}`)
	r.on("DELETE /api/prompts/"+joID, 200, `{"success":true}`)

	if out := r.mustRun("", "prompts", "list"); strings.Contains(out, "Two") || !strings.Contains(out, `"hasMore":true`) {
		t.Errorf("one page: %s", out)
	}
	if out := r.mustRun("", "prompts", "list", "--all"); !strings.Contains(out, "One") || !strings.Contains(out, "Two") {
		t.Errorf("--all: %s", out)
	}
	// The server says yes to an ID that doesn't exist, so the CLI has to look.
	r.fails("no saved prompt", "prompts", "rename", goneID, "New")
	r.fails("no saved prompt", "prompts", "delete", "-y", joID, goneID)
	r.fails("can't be empty", "prompts", "create", "--title", "T", "--prompt", "-", "--image", storedURL)
	r.fails("--yes", "prompts", "delete", joID)
	r.wrote()

	r.mustRun("", "prompts", "rename", joID, "New")
	r.mustRun("", "prompts", "delete", "-y", joID)
	r.mustRun("a long\nprompt\n", "prompts", "create", "--title", "T", "--prompt", "-", "--image", "https://x.test/a.png")
	r.mustRun("", "prompts", "create", "--title", "T", "--prompt", "p", "--image", "image:"+imageID)
	r.wrote(
		"PATCH /api/prompts/"+joID+` {"title":"New"}`,
		"DELETE /api/prompts/"+joID,
		`POST /api/prompts {"imageUrl":"https://x.test/a.png","prompt":"a long\nprompt","title":"T"}`,
		`POST /api/prompts {"imageUrl":"/api/media/images/`+imageID+`","prompt":"p","title":"T"}`,
	)
}

func TestQuotes(t *testing.T) {
	r := newRecorder(t)
	list := `{"data":[{"id":"` + samID + `","text":"Hello"}]}`
	r.on("GET /api/quotes", 200, list)
	r.on("POST /api/quotes", 201, list)
	r.on("PATCH /api/quotes/"+samID, 200, `{"success":true}`)
	r.on("DELETE /api/quotes/"+samID, 200, `{"success":true}`)
	if out := r.mustRun("", "quotes", "list", "-o", "csv"); !strings.Contains(out, samID+",Hello") {
		t.Errorf("list: %s", out)
	}
	r.fails("no quotes on stdin", "quotes", "create", "-")
	r.fails("no quote has this ID", "quotes", "delete", "-y", samID, goneID)
	r.wrote()
	r.mustRun("", "quotes", "create", "Hello", "Bye")
	r.mustRun("Hello\r\n\n  Bye \n", "quotes", "create", "-")
	r.mustRun("", "quotes", "update", samID, " Hi ")
	r.mustRun("", "quotes", "delete", "-y", samID)
	r.wrote(
		`POST /api/quotes {"texts":["Hello","Bye"]}`,
		`POST /api/quotes {"texts":["Hello","Bye"]}`,
		"PATCH /api/quotes/"+samID+` {"text":"Hi"}`,
		"DELETE /api/quotes/"+samID,
	)
}
