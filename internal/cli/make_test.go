package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
)

const jobID = "0a1b2c3d-0000-4000-8000-0000000000aa"

// studio fakes prices and jobs the way Mako Studio does them: one job per key.
type studio struct {
	*recorder
	price  string
	keys   []string          // of every send, repeats included
	jobs   map[string]string // key to request
	states []string          // what each look at the job answers; the last one stays
	send   func(w http.ResponseWriter, n int) bool
}

func newStudio(t *testing.T) *studio {
	s := &studio{
		recorder: newRecorder(t), jobs: map[string]string{},
		price: `{"usd":0.3,"line":"About $0.30.","note":"Billed to your key."}`,
		states: []string{
			`"status":"running"`,
			`"status":"succeeded","somethingNew":7,"result":{"success":true,"resultUrls":["/api/media/images/` + imageID + `"]}`,
		},
	}
	s.routes["POST /api/cli/quote"] = func(w http.ResponseWriter, r *http.Request) { reply(200, s.price)(w, r) }
	s.routes["POST /api/cli/jobs"] = func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		key := r.Header.Get("Idempotency-Key")
		s.keys = append(s.keys, key)
		if s.send != nil && !s.send(w, len(s.keys)) {
			return
		}
		if saved, ok := s.jobs[key]; ok && saved != string(b) {
			reply(409, `{"error":"used","code":"IDEMPOTENCY_CONFLICT"}`)(w, r)
			return
		}
		s.jobs[key] = string(b)
		reply(202, `{"id":"`+jobID+`","kind":"image","status":"queued"}`)(w, r)
	}
	s.routes["GET /api/cli/jobs/"+jobID] = func(w http.ResponseWriter, r *http.Request) {
		state := s.states[0]
		if len(s.states) > 1 {
			s.states = s.states[1:]
		}
		reply(200, `{"id":"`+jobID+`","kind":"image",`+state+`}`)(w, r)
	}
	s.routes["GET /api/cli/models"] = reply(200, `{"models":[
		{"kind":"video","id":"old","name":"Old","legacy":true,"modes":["text-to-video","image-to-video"]},
		{"kind":"video","id":"k4","name":"K4","supportsEndFrame":true,"endFrameAlone":true,"modes":["text-to-video","image-to-video"],"maxReferenceImages":7,"defaults":{"mode":"text-to-video","duration":"5","audioEnabled":true}},
		{"kind":"video","id":"k3","name":"K3","supportsEndFrame":true,"modes":["text-to-video","image-to-video"],"maxReferenceImages":0,"defaults":{"mode":"text-to-video"}},
		{"kind":"video","id":"veo","name":"Veo","supportsEndFrame":true,"modes":["image-to-video","first-last-frame"],"defaults":{"mode":"image-to-video","audioEnabled":true,"generateAudio":true}}]}`)
	return s
}

// input is the one job that was started, as sent.
func (s *studio) input() string {
	s.t.Helper()
	if len(s.jobs) != 1 {
		s.t.Fatalf("%d jobs started", len(s.jobs))
	}
	for key, body := range s.jobs {
		delete(s.jobs, key)
		return body
	}
	return ""
}

func (s *studio) savedRuns() []string {
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.config), "runs", "*"))
	return files
}

func TestImageAsksBeforePaying(t *testing.T) {
	s := newStudio(t)
	image := []string{"image", "--prompt", "a cat"}
	s.fails("--yes", image...)
	s.tty = true
	for _, price := range []string{s.price, `{"usd":null,"line":"No price available.","note":"This is a paid run."}`} {
		s.price = price
		_, errOut, err := s.run("n\n", image...)
		if err == nil || !strings.Contains(errOut, "Go ahead? [y/N]") || !strings.Contains(errOut, "paid run") && !strings.Contains(errOut, "$0.30") {
			t.Errorf("err %v, stderr %s", err, errOut)
		}
	}
	out := s.mustRun("", append(image, "--dry-run")...)
	if !strings.Contains(out, `"usd":null`) || !strings.Contains(out, `"input":{"prompt":"a cat"}`) {
		t.Errorf("dry run: %s", out)
	}
	if len(s.keys) != 0 {
		t.Fatal("something was started without a yes")
	}
	out = s.mustRun("y\n", image...)
	if got := s.input(); got != `{"kind":"image","input":{"prompt":"a cat"}}` {
		t.Errorf("sent %s", got)
	}
	if !strings.Contains(out, `"somethingNew":7`) || !strings.Contains(out, `"succeeded"`) {
		t.Errorf("out %s", out)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(s.keys[0]) {
		t.Errorf("key %q isn't a UUID", s.keys[0])
	}
	if left := s.savedRuns(); len(left) != 0 {
		t.Errorf("runs left: %v", left)
	}
	// Free work doesn't ask.
	s.price = `{"usd":0,"line":"Free.","note":""}`
	s.mustRun("", image...)
}

func TestBlockedBillingUploadsNothing(t *testing.T) {
	s := newStudio(t)
	uploads := s.uploads()
	s.me = map[string]any{"access": map[string]any{"canCreate": false, "message": "The trial has ended."}}
	s.fails("trial has ended", "image", "--prompt", "x", "--yes", "--image", file(t, "a.png"))
	if *uploads != 0 {
		t.Error("uploaded anyway")
	}
}

func TestMissingPermissionOrKeyUploadsNothing(t *testing.T) {
	photo, movie := file(t, "a.png"), file(t, "a.mp4")
	readOnly := map[string]any{"token": map[string]any{"scopes": []string{"read"}}}
	noFal := map[string]any{"connections": map[string]any{"fal": false}}
	member := map[string]any{"connections": map[string]any{"fal": false}, "role": "member"}
	image := []string{"image", "--prompt", "x", "--image", photo}
	swap := []string{"video", "swap", movie, "--confirm-face-rights"}
	for _, c := range []struct {
		me   map[string]any
		want string
		args []string
	}{
		{readOnly, "Create permission. Unset MAKO_TOKEN, then run: mako auth login", image},
		{readOnly, "Create permission. Unset MAKO_TOKEN, then run: mako auth login", []string{"video", "edit", "trim", movie}},
		{noFal, "Add one in Settings, Connections", image},
		{member, "Ask a workspace owner", image},
		{noFal, "fal key", []string{"video", "--prompt", "x", "--model", "k4", "--start-image", photo}},
		{noFal, "fal key", []string{"video", "captions", movie}},
		{noFal, "fal key", append(swap, "--model", "e")},
		{noFal, "fal key", []string{"video", "upgrade", videoID}},
		{noFal, "fal key", []string{"voiceover", "--script", "x"}},
		{noFal, "fal key", []string{"talk", "--character", samID, "--quote", "x", "--image", photo, "--confirm-face-rights"}},
		{noFal, "fal key", []string{"characters", "sheet", "build", samID}},
		{nil, "mako models --kind swap", swap},
	} {
		s := newStudio(t)
		uploads := s.uploads()
		s.me = c.me
		s.fails(c.want, append(slices.Clone(c.args), "--yes")...)
		if *uploads != 0 || len(s.keys) != 0 {
			t.Errorf("%v: %d uploads and %d jobs sent", c.args, *uploads, len(s.keys))
		}
	}

	s := newStudio(t)
	s.uploads()
	s.me = map[string]any{"token": readOnly["token"], "connections": noFal["connections"]}
	if out := s.mustRun("", "image", "--prompt", "x", "--dry-run"); !strings.Contains(out, `"usd":0.3`) || len(s.keys) != 0 {
		t.Errorf("dry run: %s, %d jobs sent", out, len(s.keys))
	}
	// These don't use fal.
	s.me = noFal
	s.mustRun("", "video", "edit", "trim", movie, "--yes")
	s.mustRun("", "characters", "sheet", "build", samID, "--grid", "--yes")
	// The model may come from --input.
	s.me = nil
	settings := file(t, "s.json")
	if err := os.WriteFile(settings, []byte(`{"engine":"e"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.mustRun("", append(slices.Clone(swap), "--input", settings, "--yes")...)
}

// A lost answer must never lead to a second job.
func TestLostAnswerIsNotPaidTwice(t *testing.T) {
	s := newStudio(t)
	lost := true
	s.send = func(w http.ResponseWriter, _ int) bool {
		if lost {
			w.WriteHeader(502)
		}
		return !lost
	}
	_, errOut, err := s.run("", "image", "--prompt", "a <b> & c", "--yes")
	if err == nil {
		t.Fatal("no error")
	}
	if len(s.keys) < 2 || len(slices.Compact(slices.Clone(s.keys))) != 1 {
		t.Errorf("keys %v", s.keys)
	}
	key := s.keys[0]
	if !strings.Contains(errOut, "mako jobs resume "+key) || len(s.savedRuns()) != 1 {
		t.Errorf("stderr %s, runs %v", errOut, s.savedRuns())
	}
	info, statErr := os.Stat(s.savedRuns()[0])
	if statErr != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("saved run: %v, %v", info, statErr)
	}
	if out := s.mustRun("", "jobs", "resume"); !strings.Contains(out, key) {
		t.Errorf("list: %s", out)
	}

	// Another person's login can't send it.
	s.me = map[string]any{"user": map[string]any{"id": "u2"}}
	s.fails("no run", "jobs", "resume", key)
	s.me = nil

	// A refusal while resuming says nothing about the first try, so it is kept.
	s.send = func(w http.ResponseWriter, _ int) bool {
		w.WriteHeader(402)
		_, _ = io.WriteString(w, `{"error":"Billing","code":"BILLING_REQUIRED"}`)
		return false
	}
	s.fails("Billing", "jobs", "resume", key)
	if len(s.savedRuns()) != 1 {
		t.Fatal("the run was forgotten")
	}

	s.send = nil
	s.mustRun("", "jobs", "resume", key)
	if _, ok := s.jobs[key]; !ok || len(s.jobs) != 1 || len(s.savedRuns()) != 0 {
		t.Errorf("jobs %v, runs %v", s.jobs, s.savedRuns())
	}
	var body struct{ Input struct{ Prompt string } }
	if err := json.Unmarshal([]byte(s.input()), &body); err != nil || body.Input.Prompt != "a <b> & c" {
		t.Errorf("prompt %q, %v", body.Input.Prompt, err)
	}
}

func TestRefusedRunIsForgotten(t *testing.T) {
	s := newStudio(t)
	s.send = func(w http.ResponseWriter, _ int) bool {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":"Prompt too long"}`)
		return false
	}
	s.uploads()
	_, errOut, err := s.run("", "image", "--prompt", "x", "--yes", "--image", file(t, "a.png"))
	if err == nil || len(s.savedRuns()) != 0 || strings.Contains(errOut, "resume") || !strings.Contains(errOut, "file:/api/files/ws1/general/up1.png") {
		t.Errorf("err %v, stderr %s, runs %v", err, errOut, s.savedRuns())
	}
}

func TestDiscardRun(t *testing.T) {
	s := newStudio(t)
	s.send = func(w http.ResponseWriter, _ int) bool { w.WriteHeader(500); return false }
	_, _, _ = s.run("", "image", "--prompt", "x", "--yes")
	s.fails("which run", "jobs", "resume", "--discard")
	s.mustRun("", "jobs", "resume", "--discard", s.keys[0])
	if len(s.savedRuns()) != 0 {
		t.Error("still saved")
	}
}

func TestNothingIsSentIfTheRunCannotBeSaved(t *testing.T) {
	s := newStudio(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.config), "runs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.fails("nothing was sent", "image", "--prompt", "x", "--yes")
	if len(s.keys) != 0 {
		t.Error("sent anyway")
	}
}

func TestInterruptedWaitLeavesTheJob(t *testing.T) {
	s := newStudio(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.routes["GET /api/cli/jobs/"+jobID] = func(w http.ResponseWriter, r *http.Request) {
		reply(200, `{"id":"`+jobID+`","status":"running"}`)(w, r)
		cancel()
	}
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: s.url, Secrets: s.secrets, Out: &out, Err: &errOut, Poll: 20 * time.Millisecond}
	err := Execute(ctx, a, []string{"image", "--prompt", "x", "--yes"})
	if err == nil || !strings.Contains(errOut.String(), "mako jobs wait "+jobID) {
		t.Errorf("err %v, stderr %s", err, errOut.String())
	}
}

func TestWaitReportsHowItEnded(t *testing.T) {
	for state, want := range map[string]string{
		`"status":"failed","error":{"error":"Blocked by the model","code":"CONTENT","retryable":false,"requestId":"r1"}`: `"requestId": "r1"`,
		`"status":"unknown","error":{"error":"Check Assets","code":"OUTCOME_UNKNOWN","retryable":false}`:                 `"code": "OUTCOME_UNKNOWN"`,
		`"status":"failed"`:  "without a result",
		`"status":"paused"`:  "Update the mako command",
		`"status":"queued2"`: "Update the mako command",
	} {
		s := newStudio(t)
		s.states = []string{state}
		out, errOut, err := s.run("", "jobs", "wait", jobID)
		if err == nil || out != "" || !strings.Contains(errOut, want) {
			t.Errorf("%s: err %v, out %s, stderr %s", state, err, out, errOut)
		}
		if strings.Contains(state, "failed") && strings.Contains(errOut, "keeps going") {
			t.Errorf("%s: said it keeps going", state)
		}
	}
}

func TestOutSavesTheFiles(t *testing.T) {
	s := newStudio(t)
	s.routes["GET /api/media/images/"+imageID] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "pixels")
	}
	dir := filepath.Join(t.TempDir(), "new")
	s.fails("--no-wait", "image", "--prompt", "x", "--yes", "--no-wait", "--out", dir)
	var got struct {
		Status string
		Files  []struct{ Path string }
	}
	out := s.mustRun("", "image", "--prompt", "x", "--yes", "--out", dir)
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Status != "succeeded" || len(got.Files) != 1 {
		t.Fatalf("out %s, %v", out, err)
	}
	if b, err := os.ReadFile(got.Files[0].Path); err != nil || string(b) != "pixels" {
		t.Errorf("file %q, %v", b, err)
	}
	// It was paid for, so the job is shown even when saving fails.
	s.routes["GET /api/media/images/"+imageID] = reply(404, `{"error":"Gone"}`)
	out, errOut, err := s.run("", "jobs", "wait", jobID, "--out", dir)
	if err == nil || !strings.Contains(out, imageID) || !strings.Contains(errOut, "Gone") {
		t.Errorf("err %v, out %s, stderr %s", err, out, errOut)
	}
	if out = s.mustRun("", "image", "--prompt", "x", "--yes", "--no-wait"); !strings.Contains(out, `"queued"`) {
		t.Errorf("--no-wait: %s", out)
	}
}

func TestJobsList(t *testing.T) {
	s := newStudio(t)
	s.on("GET /api/cli/jobs", 200, `{"data":[{"id":"`+jobID+`","kind":"voiceover","status":"succeeded","result":{"audioUrl":"/api/files/ws1/voice/a.wav"}}],"nextCursor":"c2","hasMore":true}`)
	out, errOut, err := s.run("", "jobs", "list", "-o", "csv")
	if err != nil || !strings.Contains(out, "file:/api/files/ws1/voice/a.wav") || !strings.Contains(errOut, "--cursor c2") {
		t.Errorf("out %s, stderr %s, err %v", out, errOut, err)
	}
}

// What each command sends, checked against the request schemas in Mako Studio.
func TestWhatEachCommandSends(t *testing.T) {
	const up1, up2 = "/api/files/ws1/general/up1.png", "/api/files/ws1/general/up2.png"
	clip, clipURL := "video:"+videoID, "/api/media/videos/"+videoID
	photo, photo2, audio, movie := file(t, "a.png"), file(t, "b.png"), file(t, "a.mp3"), file(t, "a.mp4")
	settings := file(t, "s.json")
	if err := os.WriteFile(settings, []byte(`{"seed":7,"prompt":"from file","shots":[{"prompt":"one"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input := func(body string) string {
		name := filepath.Join(t.TempDir(), "in.json")
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	const veoFrames = `{"kind":"video","input":{"audioEnabled":true,"endImageUrl":"/e.png","firstFrameUrl":"/s.png","generateAudio":true,"imageUrl":"/s.png","lastFrameUrl":"/e.png","mode":"first-last-frame","model":"veo","prompt":"p"}}`
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"video", "--prompt", "p", "--model", "veo", "--input", input(`{"imageUrl":"/s.png","endImageUrl":"/e.png"}`)}, veoFrames},
		{[]string{"video", "--prompt", "p", "--model", "veo", "--input", input(`{"mode":"first-last-frame","firstFrameUrl":"/s.png","lastFrameUrl":"/e.png"}`)}, veoFrames},
		{
			[]string{"video", "--prompt", "p", "--model", "veo", "--start-image", photo, "--input", input(`{"endImageUrl":"/e.png"}`)},
			strings.ReplaceAll(veoFrames, "/s.png", up1),
		},
		{
			[]string{"video", "--prompt", "p", "--model", "veo", "--end-image", photo, "--input", input(`{"mode":"image-to-video","imageUrl":"/s.png"}`)},
			strings.ReplaceAll(veoFrames, "/e.png", up1),
		},
		{
			[]string{"video", "--prompt", "p", "--model", "veo", "--input", input(`{"mode":"image-to-video","imageUrl":"/s.png"}`)},
			`{"kind":"video","input":{"audioEnabled":true,"generateAudio":true,"imageUrl":"/s.png","mode":"image-to-video","model":"veo","prompt":"p"}}`,
		},
		{
			[]string{"video", "--prompt", "p", "--model", "k3", "--input", input(`{"imageUrl":"/s.png","characterIds":["` + samID + `"]}`)},
			`{"kind":"video","input":{"characterId":"` + samID + `","imageUrl":"/s.png","mode":"image-to-video","model":"k3","prompt":"p"}}`,
		},
		{
			[]string{"image", "--prompt", "-", "--model", "m", "--count", "2", "--image", photo, "--image", "image:" + imageID, "--character", samID, "--web-search=false"},
			`{"kind":"image","input":{"characterIds":["` + samID + `"],"enableWebSearch":false,"imageUrls":["` + up1 + `","/api/media/images/` + imageID + `"],"model":"m","numImages":2,"prompt":"typed in"}}`,
		},
		{
			[]string{"video", "--prompt", "p", "--model", "k4", "--duration", "8", "--audio=false", "--character", samID},
			`{"kind":"video","input":{"audioEnabled":false,"characterIds":["` + samID + `"],"duration":"8","mode":"text-to-video","model":"k4","prompt":"p"}}`,
		},
		{
			[]string{"video", "--prompt", "p", "--model", "k3", "--start-image", photo, "--character", samID},
			`{"kind":"video","input":{"characterId":"` + samID + `","imageUrl":"` + up1 + `","mode":"image-to-video","model":"k3","prompt":"p"}}`,
		},
		{
			[]string{"video", "--prompt", "p", "--model", "k4", "--end-image", photo},
			`{"kind":"video","input":{"audioEnabled":true,"duration":"5","endImageUrl":"` + up1 + `","mode":"image-to-video","model":"k4","prompt":"p"}}`,
		},
		{
			[]string{"video", "--prompt", "p", "--model", "veo", "--start-image", photo, "--end-image", photo2, "--audio=false"},
			`{"kind":"video","input":{"audioEnabled":false,"endImageUrl":"` + up2 + `","firstFrameUrl":"` + up1 + `","generateAudio":false,"imageUrl":"` + up1 + `","lastFrameUrl":"` + up2 + `","mode":"first-last-frame","model":"veo","prompt":"p"}}`,
		},
		{
			[]string{"video", "--input", settings, "--model", "k3", "--prompt", "flag wins"},
			`{"kind":"video","input":{"mode":"text-to-video","model":"k3","prompt":"flag wins","seed":7,"shots":[{"prompt":"one"}]}}`,
		},
		{
			[]string{"video", "captions", clip, "--highlight=false", "--keyterm", "Mako"},
			`{"kind":"captions","input":{"highlight":false,"keyterms":["Mako"],"sourceUrl":"` + clipURL + `"}}`,
		},
		{
			[]string{"video", "swap", clip, "--model", "e", "--character", samID, "--confirm-face-rights"},
			`{"kind":"swap","input":{"characterIds":["` + samID + `"],"consent":true,"engine":"e","sourceUrl":"` + clipURL + `"}}`,
		},
		{[]string{"video", "upgrade", clip}, `{"kind":"upgrade","input":{"videoId":"` + videoID + `"}}`},
		{
			[]string{"video", "edit", "join", clip, movie},
			`{"kind":"edit","input":{"operation":"concat","videoUrls":["` + clipURL + `","` + up1 + `"]}}`,
		},
		{
			[]string{"video", "edit", "join", clip, movie, "--transition", "crossfade", "--transition-seconds", "0.5"},
			`{"kind":"edit","input":{"operation":"transition","transitionDuration":0.5,"transitionType":"crossfade","videoUrls":["` + clipURL + `","` + up1 + `"]}}`,
		},
		{
			[]string{"video", "edit", "trim", clip, "--end", "2.5"},
			`{"kind":"edit","input":{"endTime":2.5,"operation":"trim","startTime":0,"videoUrl":"` + clipURL + `"}}`,
		},
		{
			[]string{"video", "edit", "voiceover", clip, audio, "--replace-sound"},
			`{"kind":"edit","input":{"audioUrl":"` + up1 + `","mixMode":"replace","operation":"voiceover","videoUrl":"` + clipURL + `"}}`,
		},
		{[]string{"voiceover", "--script", "hi", "--voice", "V"}, `{"kind":"voiceover","input":{"script":"hi","voice":"V"}}`},
		{
			[]string{"voiceover", "--script", "hi", "--voice-sample", audio, "--confirm-voice-rights"},
			`{"kind":"voiceover","input":{"script":"hi","voiceConsent":true,"voiceSampleUrl":"` + up1 + `"}}`,
		},
		{
			[]string{"talk", "--character", samID, "--quote", "hi", "--image", photo, "--captions", "--confirm-face-rights"},
			`{"kind":"talking-character","input":{"captions":true,"characterId":"` + samID + `","faceConsent":true,"imageUrl":"` + up1 + `","quote":"hi"}}`,
		},
		{[]string{"characters", "sheet", "build", samID}, `{"kind":"sheet","input":{"entityType":"character","id":"` + samID + `","mode":"ai"}}`},
		{[]string{"products", "sheet", "build", samID, "--grid"}, `{"kind":"sheet","input":{"entityType":"product","id":"` + samID + `","mode":"grid"}}`},
	} {
		s := newStudio(t)
		s.uploads()
		_, errOut, err := s.run("typed in\n", append(c.args, "--yes")...)
		if err != nil {
			t.Errorf("%v: %s", c.args, errOut)
			continue
		}
		if got := s.input(); got != c.want {
			t.Errorf("%v\n sent %s\n want %s", c.args, got, c.want)
		}
	}
}

func TestMakersRefuseBeforeSending(t *testing.T) {
	s := newStudio(t)
	uploads := s.uploads()
	photo, audio, movie := file(t, "a.png"), file(t, "a.mp3"), file(t, "a.mp4")
	consent := file(t, "c.json")
	if err := os.WriteFile(consent, []byte(`{"faceConsent":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sample := file(t, "v.json")
	if err := os.WriteFile(sample, []byte(`{"voiceSampleUrl":"/api/files/ws1/voice/a.wav"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"add --prompt":             {"image"},
		"Choose from: k4, k3, veo": {"video", "--prompt", "x"},
		`no video model "nope"`:    {"video", "--prompt", "x", "--model", "nope", "--start-image", photo},
		"k3 needs a start frame":   {"video", "--prompt", "x", "--model", "k3", "--end-image", photo},
		"doesn't use an end":       {"video", "--prompt", "x", "--model", "old", "--start-image", photo, "--end-image", photo},
		"unknown command":          {"video", "captoins"},
		"needs its own flag":       {"talk", "--input", consent, "--character", samID, "--quote", "x", "--image", photo, "--confirm-face-rights"},
		"animate the person":       {"talk", "--character", samID, "--quote", "x", "--image", photo},
		"clone and use it":         {"voiceover", "--script", "x", "--voice-sample", audio},
		"--confirm-voice-rights":   {"voiceover", "--script", "x", "--input", sample},
		"edit the people":          {"video", "swap", movie, "--model", "e"},
		"isn't a video":            {"video", "captions", photo},
		"needs --transition":       {"video", "edit", "join", movie, movie, "--transition-seconds", "1"},
		"must be a JSON object":    {"image", "--prompt", "x", "--input", movie},
		"only one setting":         {"image", "--prompt", "-", "--input", "-"},
	} {
		if _, _, err := s.run("{}", append(args, "--yes")...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
	if *uploads != 0 || len(s.keys) != 0 {
		t.Errorf("%d uploads and %d jobs sent", *uploads, len(s.keys))
	}
}

func TestVideoRefusesModesTheModelCannotRun(t *testing.T) {
	s := newStudio(t)
	uploads, prices := s.uploads(), 0
	s.routes["POST /api/cli/quote"] = func(w http.ResponseWriter, r *http.Request) { prices++; reply(200, s.price)(w, r) }
	photo, settings := file(t, "a.png"), file(t, "s.json")
	for _, c := range []struct {
		model, input, want string
		args               []string
	}{
		{"veo", `{}`, "Add --start-image", nil},
		{"veo", `{"imageUrl":""}`, "Add --start-image", nil},
		{"veo", `{}`, "Add --start-image", []string{"--end-image", photo}},
		{"veo", `{"endImageUrl":"/e.png"}`, "Add --start-image", nil},
		{"veo", `{"mode":"image-to-video"}`, "Add --start-image", nil},
		{"veo", `{"mode":"first-last-frame","imageUrl":"/s.png"}`, "Add --end-image", nil},
		{"k3", `{"mode":"first-last-frame","imageUrl":"/s.png","endImageUrl":"/e.png"}`, "It can do: text-to-video, image-to-video", nil},
	} {
		if err := os.WriteFile(settings, []byte(c.input), 0o600); err != nil {
			t.Fatal(err)
		}
		s.fails(c.want, append([]string{"video", "--prompt", "p", "--yes", "--model", c.model, "--input", settings}, c.args...)...)
	}
	if *uploads != 0 || prices != 0 || len(s.keys) != 0 {
		t.Errorf("%d uploads, %d price checks and %d jobs sent", *uploads, prices, len(s.keys))
	}
}

func TestLastFrame(t *testing.T) {
	s := newStudio(t)
	s.on("POST /api/videos/"+videoID+"/last-frame", 200, `{"url":"`+storedURL+`"}`)
	if out := s.mustRun("", "video", "last-frame", "video:"+videoID); !strings.Contains(out, `"key":"file:`+storedURL+`"`) {
		t.Errorf("out %s", out)
	}
}

func TestImprovePrompt(t *testing.T) {
	const path = "POST /api/copilot/improve"
	args := []string{"prompts", "improve", "-", "--model", "k4", "--start", "image", "--character", samID}
	s := newStudio(t)
	sent := 0
	s.routes[path] = func(w http.ResponseWriter, r *http.Request) {
		sent++
		b, _ := io.ReadAll(r.Body)
		want := `{"prompt":"typed in","targetModel":"k4","settings":{"start":"image"},"characterIds":["` + samID + `"]}`
		if string(b) != want {
			t.Errorf("sent %s\nwant %s", b, want)
		}
		reply(200, `{"prompt":"Better","provider":"anthropic"}`)(w, r)
	}
	if _, _, err := s.run("typed in\n", args...); err == nil || !strings.Contains(err.Error(), "may cost money") || sent != 0 {
		t.Errorf("without --yes: sent %d, %v", sent, err)
	}
	yes := slices.Concat(args, []string{"--yes"})
	if out := s.mustRun("typed in\n", yes...); !strings.Contains(out, "Better") || sent != 1 {
		t.Errorf("sent %d, out %s", sent, out)
	}
	s.routes[path] = func(w http.ResponseWriter, r *http.Request) {
		sent++
		reply(503, `{"error":"Busy","retryable":true}`)(w, r)
	}
	if _, _, err := s.run("typed in\n", yes...); err == nil || sent != 2 {
		t.Errorf("a failed rewrite was sent %d times, %v", sent-1, err)
	}
	s.me = map[string]any{"connections": map[string]any{"fal": true}}
	if _, _, err := s.run("typed in\n", yes...); err == nil || !strings.Contains(err.Error(), "ChatGPT plan or a Claude key") || sent != 2 {
		t.Errorf("no provider: sent %d, %v", sent, err)
	}
}

// Three jobs, where one fails and one can't be read.
func TestWaitForSeveralJobs(t *testing.T) {
	s := newStudio(t)
	s.routes["GET /api/media/images/"+imageID] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "pixels")
	}
	s.on("GET /api/cli/jobs/"+samID, 200, `{"id":"`+samID+`","status":"failed","error":{"error":"Blocked","code":"CONTENT_POLICY"}}`)
	dir := t.TempDir()
	out, errOut, err := s.run("", "jobs", "wait", samID, goneID, jobID, "--out", dir)
	var got []struct {
		ID, Status   string
		SomethingNew int
		Error        *struct{ Error, Code string }
		Files        []struct{ Path string }
	}
	if jsonErr := json.Unmarshal([]byte(out), &got); jsonErr != nil || len(got) != 3 {
		t.Fatalf("%v: %s", jsonErr, out)
	}
	if got[0].Error == nil || got[0].Error.Code != "CONTENT_POLICY" || got[0].Files != nil {
		t.Errorf("failed job: %+v", got[0])
	}
	if got[1].ID != goneID || got[1].Error == nil || got[1].Error.Code != "NOT_FOUND" {
		t.Errorf("missing job: %+v", got[1])
	}
	if got[2].Status != "succeeded" || got[2].Error != nil || got[2].SomethingNew != 7 || len(got[2].Files) != 1 {
		t.Errorf("good job: %+v", got[2])
	}
	if code := commands.ExitCode(err); code != commands.ExitJobFailed || !strings.Contains(errOut, "2 of 3 jobs") {
		t.Errorf("exit %d, stderr %s", code, errOut)
	}
	if saved, _ := os.ReadDir(dir); len(saved) != 1 {
		t.Errorf("%d files saved", len(saved))
	}

	if out = s.mustRun("", "jobs", "wait", jobID, jobID); strings.Count(out, `"succeeded"`) != 2 || strings.Contains(out, `"files"`) {
		t.Errorf("without --out: %s", out)
	}
	if out, _, _ = s.run("", "jobs", "wait", jobID, goneID, "-o", "csv"); !strings.Contains(out, goneID) {
		t.Errorf("csv: %s", out)
	}
}

// Losing touch with a paid job must not look like a failure that is safe to repeat.
func TestLosingTouchAfterStarting(t *testing.T) {
	s := newStudio(t)
	s.on("GET /api/cli/jobs/"+jobID, 500, ``)
	exit, f := s.exit("image", "--prompt", "x", "--yes")
	if exit != commands.ExitUnknown || f.Code != "STILL_RUNNING" {
		t.Errorf("exit %d, %+v", exit, f)
	}
	if exit, _ = s.exit("jobs", "wait", jobID); exit != commands.ExitUnavailable {
		t.Errorf("waiting is safe to repeat, but the exit is %d", exit)
	}
}

func TestDryRunUploadsNothing(t *testing.T) {
	photo, photo2, audio, movie := file(t, "a.PNG"), file(t, "b.png"), file(t, "a.mp3"), file(t, "a.mp4")
	heic, heif := file(t, "a.HEIC"), file(t, "b.heif")
	const first, second = "/api/files/id-Acme/uploads/dry-run-1", "/api/files/id-Acme/uploads/dry-run-2"
	for _, c := range []struct {
		args  []string
		sent  []string
		shown []string
	}{
		{[]string{"image", "--prompt", "x", "--image", photo, "--image", "image:" + imageID}, []string{first + ".png", "/api/media/images/" + imageID}, []string{photo, "/api/media/images/" + imageID}},
		{[]string{"video", "--prompt", "x", "--model", "veo", "--start-image", photo, "--end-image", photo2}, []string{first + ".png", second + ".png"}, []string{photo, photo2}},
		{[]string{"video", "captions", movie}, []string{first + ".mp4"}, []string{movie}},
		{[]string{"video", "swap", movie, "--model", "e", "--confirm-face-rights"}, []string{first + ".mp4"}, []string{movie}},
		{[]string{"video", "edit", "join", movie, "video:" + videoID}, []string{first + ".mp4"}, []string{movie}},
		{[]string{"video", "edit", "voiceover", movie, audio}, []string{first + ".mp4", second + ".mp3"}, []string{movie, audio}},
		{[]string{"voiceover", "--script", "x", "--voice-sample", audio, "--confirm-voice-rights"}, []string{first + ".mp3"}, []string{audio}},
		{[]string{"talk", "--character", samID, "--quote", "x", "--image", photo, "--confirm-face-rights"}, []string{first + ".png"}, []string{photo}},
		{[]string{"talk", "--character", samID, "--quote", "x", "--image", heic, "--confirm-face-rights"}, []string{first + ".jpg"}, []string{heic}},
		{[]string{"image", "--prompt", "x", "--image", heif}, []string{first + ".jpg"}, []string{heif}},
	} {
		s := newStudio(t)
		uploads, quoted := s.uploads(), ""
		s.routes["POST /api/cli/quote"] = func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			quoted = string(b)
			reply(200, s.price)(w, r)
		}
		out := s.mustRun("", append(c.args, "--dry-run")...)
		if *uploads != 0 || len(s.keys) != 0 {
			t.Errorf("%v: %d uploads and %d jobs", c.args, *uploads, len(s.keys))
		}
		for _, want := range c.sent {
			if !strings.Contains(quoted, `"`+want+`"`) {
				t.Errorf("%v: %s isn't in %s", c.args, want, quoted)
			}
		}
		for _, want := range c.shown {
			if !strings.Contains(out, `"`+want+`"`) {
				t.Errorf("%v: %s isn't in %s", c.args, want, out)
			}
		}
		if strings.Contains(out, "dry-run-") || !strings.Contains(out, `"usd":0.3`) {
			t.Errorf("%v printed %s", c.args, out)
		}
	}
}
