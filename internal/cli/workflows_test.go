package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
)

const (
	flowID  = "0a1b2c3d-0000-4000-8000-0000000000f1"
	batchID = "0a1b2c3d-0000-4000-8000-0000000000b1"
	flow    = `{"id":"` + flowID + `","name":"Ad","nodes":[{"id":"n1","type":"prompt","position":{"x":0,"y":0},"data":{}}],"edges":[],"appConfig":null,"updatedAt":"2026-01-01"}`
)

// flowServer runs batches by the server's own rules: a step is sent once, only
// when what it needs is done, and at most two at a time.
type flowServer struct {
	*recorder
	mu      sync.Mutex
	status  string
	tasks   []map[string]any
	steps   map[string]map[string]any
	sent    []string
	running int
	most    int
	starts  []map[string]any
	pending int
	// step can answer for the server. It returns true when it did.
	step func(w http.ResponseWriter, id string) bool
}

func newFlowServer(t *testing.T) *flowServer {
	f := &flowServer{recorder: newRecorder(t), status: "running", steps: map[string]map[string]any{}, pending: 4}
	for _, task := range []struct {
		id   string
		row  int
		deps []string
	}{{"t1", -1, []string{}}, {"t2", 0, []string{"t1"}}, {"t3", 1, []string{"t1"}}, {"t4", 2, []string{"t1"}}} {
		f.tasks = append(f.tasks, map[string]any{"id": task.id, "row": task.row, "deps": task.deps, "nodeId": "n"})
	}
	base := "/api/workflows/" + flowID + "/batches"
	f.routes["POST "+base+"/quote"] = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"cents": 125, "pending": f.pending, "reused": 1, "confirmation": "c1", "somethingNew": 7})
	}
	f.routes["POST "+base] = func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.starts = append(f.starts, body)
		f.write(w)
	}
	f.routes["GET "+base] = func(w http.ResponseWriter, _ *http.Request) { f.write(w) }
	f.routes["GET "+base+"/"+batchID] = f.routes["GET "+base]
	f.routes["DELETE "+base+"/"+batchID] = func(w http.ResponseWriter, _ *http.Request) { f.status = "stopped"; f.write(w) }
	for _, task := range f.tasks {
		id := task["id"].(string)
		f.routes["POST "+base+"/"+batchID+"/steps/"+id] = func(w http.ResponseWriter, _ *http.Request) { f.runStep(w, task) }
	}
	return f
}

func (f *flowServer) write(w http.ResponseWriter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"id": batchID, "status": f.status, "tasks": f.tasks, "steps": f.steps})
}

func (f *flowServer) runStep(w http.ResponseWriter, task map[string]any) {
	id := task["id"].(string)
	if f.step != nil && f.step(w, id) {
		return
	}
	f.mu.Lock()
	ok := f.status == "running" && f.steps[id] == nil && f.running < 2
	for _, d := range task["deps"].([]string) {
		ok = ok && f.steps[d]["status"] == "done"
	}
	if !ok {
		f.mu.Unlock()
		reply(409, `{"error":"Step is not ready or already sent."}`)(w, nil)
		return
	}
	f.sent = append(f.sent, id)
	f.steps[id] = map[string]any{"status": "started"}
	f.running++
	f.most = max(f.most, f.running)
	f.mu.Unlock()
	time.Sleep(10 * time.Millisecond)
	f.mu.Lock()
	f.running--
	f.steps[id] = map[string]any{"status": "done", "updates": map[string]any{"imageUrl": "/api/media/images/" + imageID}}
	if len(f.steps) == len(f.tasks) && f.running == 0 {
		f.status = "done"
	}
	f.mu.Unlock()
	f.write(w)
}

func TestWorkflowRun(t *testing.T) {
	f := newFlowServer(t)
	f.fails("--yes", "workflows", "run", flowID)
	if out := f.mustRun("", "workflows", "run", flowID, "--dry-run"); !strings.Contains(out, `"somethingNew":7`) {
		t.Errorf("dry run: %s", out)
	}
	f.tty = true
	_, errOut, err := f.run("n\n", "workflows", "run", flowID)
	if err == nil || !strings.Contains(errOut, "$1.25 for 4 steps") {
		t.Errorf("err %v, stderr %s", err, errOut)
	}
	f.pending = 0
	f.fails("--all", "workflows", "run", flowID, "--yes")
	f.pending = 4
	if len(f.starts)+len(f.sent) != 0 {
		t.Fatal("started without a yes")
	}

	f.routes["GET /api/media/images/"+imageID] = reply(200, "pixels")
	dir := filepath.Join(t.TempDir(), "new")
	out := f.mustRun("y\n", "workflows", "run", flowID, "--draft", "--all", "--out", dir)
	slices.Sort(f.sent)
	if !slices.Equal(f.sent, []string{"t1", "t2", "t3", "t4"}) || f.most != 2 {
		t.Errorf("sent %v, %d at once", f.sent, f.most)
	}
	start := f.starts[0]
	nonce, _ := start["nonce"].(string)
	delete(start, "nonce")
	got, _ := json.Marshal(start)
	if string(got) != `{"confirmation":"c1","confirmed":true,"draft":true,"mode":"all"}` || len(nonce) != 36 {
		t.Errorf("started with %s, nonce %q", got, nonce)
	}
	if !strings.Contains(out, `"status":"done"`) {
		t.Errorf("out %s", out)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Errorf("files %v", files)
	}
}

func TestWorkflowNeedsCreatePermission(t *testing.T) {
	f := newFlowServer(t)
	f.me = map[string]any{"token": map[string]any{"scopes": []string{"read"}}}
	f.fails("Create permission. Unset MAKO_TOKEN, then run: mako auth login", "workflows", "run", flowID, "--yes")
	f.fails("Create permission. Unset MAKO_TOKEN, then run: mako auth login", "workflows", "resume", flowID)
	if len(f.starts)+len(f.sent) != 0 {
		t.Errorf("%d runs and %d steps sent", len(f.starts), len(f.sent))
	}
	// Steps may not need fal, so the server decides.
	f.me = map[string]any{"connections": map[string]any{"fal": false}}
	f.mustRun("", "workflows", "run", flowID, "--yes")
}

func TestWorkflowStepFailure(t *testing.T) {
	f := newFlowServer(t)
	f.step = func(w http.ResponseWriter, id string) bool {
		if id != "t1" {
			return false
		}
		f.mu.Lock()
		f.sent = append(f.sent, id)
		f.steps[id] = map[string]any{"status": "failed", "error": "No credit left"}
		f.status = "failed"
		f.mu.Unlock()
		f.write(w)
		return true
	}
	out, errOut, err := f.run("", "workflows", "run", flowID, "--yes", "-o", "csv")
	if err == nil || !strings.Contains(errOut, "ended as failed") || !strings.Contains(out, "t1,,failed,,No credit left") || !strings.Contains(out, "t2,1,waiting") {
		t.Errorf("err %v, out %s, stderr %s", err, out, errOut)
	}
	if len(f.sent) != 1 {
		t.Errorf("sent %v", f.sent)
	}
}

func TestWorkflowStepRefusedForStorage(t *testing.T) {
	f := newFlowServer(t)
	f.step = func(w http.ResponseWriter, _ string) bool {
		reply(507, `{"error":"Full","code":"STORAGE_LIMIT"}`)(w, nil)
		return true
	}
	if exit, got := f.exit("workflows", "run", flowID, "--yes"); exit != 11 || got.Code != "STORAGE_LIMIT" {
		t.Errorf("exit %d, %+v", exit, got)
	}
}

// The server answers 400 without a code when it can't save a finished step.
func TestWorkflowStepThatMayBePaidForExitsUnknown(t *testing.T) {
	f := newFlowServer(t)
	f.step = func(w http.ResponseWriter, _ string) bool {
		reply(400, `{"error":"Could not process this batch."}`)(w, nil)
		return true
	}
	if exit, got := f.exit("workflows", "run", flowID, "--yes"); exit != 13 || got.Code != "OUTCOME_UNKNOWN" {
		t.Errorf("exit %d, %+v", exit, got)
	}
}

// A lost answer may be a step that was paid for, so nothing is sent again.
func TestWorkflowLostStepIsNotRepeated(t *testing.T) {
	f := newFlowServer(t)
	tries := 0
	f.step = func(w http.ResponseWriter, id string) bool {
		tries++
		f.mu.Lock()
		f.steps[id] = map[string]any{"status": "started"}
		f.mu.Unlock()
		w.WriteHeader(502)
		return true
	}
	_, errOut, err := f.run("", "workflows", "run", flowID, "--yes")
	if err == nil || tries != 1 || !strings.Contains(errOut, "mako workflows resume "+flowID) {
		t.Errorf("err %v, %d tries, stderr %s", err, tries, errOut)
	}
	again := "`mako workflows run " + flowID + " --all`"
	for _, pick := range [][]string{nil, {"--batch", batchID}} {
		target := strings.Join(append([]string{flowID}, pick...), " ")
		_, _, err = f.run("", append([]string{"workflows", "resume", flowID}, pick...)...)
		if err == nil {
			t.Fatal("resumed with a step still started")
		}
		for _, want := range []string{"still being made", "`mako workflows status " + target + "`", "`mako workflows stop " + target + "`", "`mako assets list`", again} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("no %q in: %v", want, err)
			}
		}
	}
	// A plain run is refused after stopping, so resume can't suggest one.
	f.mustRun("", "workflows", "stop", flowID)
	f.fails(again, "workflows", "resume", flowID)
	if tries != 1 {
		t.Error("resume sent it again")
	}
}

func TestWorkflowUnknownStepSaysHowToGoOn(t *testing.T) {
	f := newFlowServer(t)
	f.step = func(w http.ResponseWriter, id string) bool {
		f.mu.Lock()
		f.steps[id] = map[string]any{"status": "failed", "error": "Status unknown. Check Assets.", "unknown": true}
		f.status = "stopped"
		f.mu.Unlock()
		f.write(w)
		return true
	}
	again := "`mako workflows run " + flowID + " --all`"
	f.fails(again, "workflows", "run", flowID, "--yes")
	f.fails(again, "workflows", "resume", flowID)
}

func TestWorkflowSaveFailureSaysHowToGetTheFile(t *testing.T) {
	f := newFlowServer(t)
	f.on("GET /api/media/images/"+imageID, 503, `{"error":"Down"}`)
	dir := filepath.Join(t.TempDir(), "my ads")
	again := "mako assets download image:" + imageID + " --out '" + dir + "'"
	_, errOut, err := f.run("", "workflows", "run", flowID, "--yes", "--out", dir)
	if commands.ExitCode(err) != 1 || commands.ErrorCode(err) != "SAVE_FAILED" || !strings.Contains(err.Error(), again) {
		t.Errorf("exit %d, %v", commands.ExitCode(err), err)
	}
	if !strings.Contains(errOut, "Get them with: "+again+"\n") {
		t.Errorf("stderr %s", errOut)
	}
}

// endsPartly makes an image and a video, and ends with t3 as given.
func (f *flowServer) endsPartly(t3 map[string]any) {
	f.step = func(w http.ResponseWriter, _ string) bool {
		f.mu.Lock()
		f.steps["t1"] = map[string]any{"status": "done", "updates": map[string]any{"imageUrl": "/api/media/images/" + imageID}}
		f.steps["t2"] = map[string]any{"status": "done", "updates": map[string]any{"videoUrl": "/api/media/videos/" + videoID}}
		f.steps["t3"] = t3
		f.status = "partial"
		f.mu.Unlock()
		f.write(w)
		return true
	}
}

func TestWorkflowSaveFailureKeepsTheExitCodeOfTheRun(t *testing.T) {
	for _, tt := range []struct {
		name string
		step map[string]any
		exit int
	}{
		{"unknown step", map[string]any{"status": "failed", "unknown": true}, 13},
		{"failed step", map[string]any{"status": "failed"}, 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowServer(t)
			f.endsPartly(tt.step)
			f.on("GET /api/media/images/"+imageID, 503, `{"error":"Down"}`)
			f.on("GET /api/media/videos/"+videoID, 200, "pixels")
			dir := t.TempDir()
			_, errOut, err := f.run("", "workflows", "run", flowID, "--yes", "--out", dir)
			if exit := commands.ExitCode(err); exit != tt.exit {
				t.Errorf("exit %d, %v", exit, err)
			}
			if !strings.Contains(errOut, "mako assets download image:"+imageID+" --out ") {
				t.Errorf("stderr %s", errOut)
			}
			if files, _ := os.ReadDir(dir); len(files) != 1 {
				t.Errorf("the file after the failed one wasn't saved: %v", files)
			}
		})
	}
}

func TestInterruptedWorkflowSaveStops(t *testing.T) {
	f := newFlowServer(t)
	f.endsPartly(map[string]any{"status": "failed", "unknown": true})
	t.Setenv("MAKO_TOKEN", tokenA)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.routes["GET /api/media/images/"+imageID] = func(http.ResponseWriter, *http.Request) { cancel() }
	f.routes["GET /api/media/videos/"+videoID] = func(http.ResponseWriter, *http.Request) { t.Error("went on after Ctrl-C") }
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: f.url, Secrets: f.secrets, Out: &out, Err: &errOut, Poll: time.Millisecond}
	err := Execute(ctx, a, []string{"workflows", "run", flowID, "--yes", "--out", t.TempDir()})
	if exit := commands.ExitCode(err); exit != 130 {
		t.Errorf("exit %d, stderr %s", exit, errOut.String())
	}
}

func TestWorkflowWaitsForTheRateLimit(t *testing.T) {
	f := newFlowServer(t)
	turned := 0
	f.step = func(w http.ResponseWriter, _ string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if turned == 1 {
			return false
		}
		turned++
		// Longer than the client waits by itself, so the command has to.
		w.WriteHeader(429)
		_, _ = io.WriteString(w, `{"error":"Generation paused.","code":"BATCH_THROTTLED","retryable":false,"retryAfterMs":20}`)
		return true
	}
	f.mustRun("", "workflows", "run", flowID, "--yes")
	if len(f.sent) != 4 {
		t.Errorf("sent %v", f.sent)
	}
}

func TestWorkflowResumeStopAndStatus(t *testing.T) {
	f := newFlowServer(t)
	f.steps["t1"] = map[string]any{"status": "done"}
	f.steps["t2"] = map[string]any{"status": "done"}
	f.mustRun("", "workflows", "resume", flowID)
	slices.Sort(f.sent)
	if !slices.Equal(f.sent, []string{"t3", "t4"}) {
		t.Errorf("sent %v", f.sent)
	}
	f.fails("nothing to resume", "workflows", "resume", flowID)
	if out := f.mustRun("", "workflows", "stop", flowID); !strings.Contains(out, `"stopped"`) {
		t.Errorf("stop: %s", out)
	}
	if out := f.mustRun("", "workflows", "status", flowID, "--batch", batchID); !strings.Contains(out, `"stopped"`) {
		t.Errorf("status: %s", out)
	}
	f.fails("isn't an ID", "workflows", "status", flowID, "--batch", "../x")
	f.on("GET /api/workflows/"+flowID+"/batches", 200, "null")
	f.fails("no runs", "workflows", "status", flowID)
}

func TestWorkflowFiles(t *testing.T) {
	r := newRecorder(t)
	path := "/api/workflows/" + flowID
	r.on("GET /api/workflows", 200, `[{"id":"`+flowID+`","name":"Ad","stepCount":3,"updatedAt":"2026-01-01"}]`)
	r.on("GET "+path, 200, flow)
	r.on("POST /api/workflows", 201, flow)
	r.on("PATCH "+path, 200, flow)
	r.on("DELETE "+path, 200, `{"success":true}`)
	if out := r.mustRun("", "workflows", "list", "-o", "csv"); !strings.Contains(out, flowID+",Ad,3,") {
		t.Errorf("list: %s", out)
	}
	exported := r.mustRun("", "workflows", "export", flowID)
	if !strings.HasPrefix(exported, `{"name":"Ad","nodes":[{"id":"n1"`) || strings.Contains(exported, "appConfig") {
		t.Errorf("export: %s", exported)
	}

	consented := file(t, "c.json")
	if err := os.WriteFile(consented, []byte(`{"nodes":[{"id":"n","type":"videoSwap","position":{"x":40,"y":-2.5},"data":{"consent":true}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r.fails("--confirm-media-rights", "workflows", "import", consented)
	r.fails("--confirm-media-rights", "workflows", "update", flowID, "--file", consented, "--yes")
	r.fails("--yes", "workflows", "update", flowID, "--file", consented, "--confirm-media-rights")
	r.fails("--name", "workflows", "update", flowID)
	r.fails("no workflow has this ID", "workflows", "delete", "-y", goneID)
	for _, bad := range []string{"[]", "{}", "x", `{"nodes":[{"id":"n"}]}`, `{"nodes":[7]}`} {
		if _, _, err := r.run(bad, "workflows", "import", "-"); err == nil {
			t.Errorf("imported %s", bad)
		}
	}
	step := func(id, position string) string {
		return `{"id":"` + id + `","type":"prompt",` + position + `"data":{}}`
	}
	good := step("ok", `"position":{"x":0,"y":0},`)
	for _, bad := range []struct{ step, want string }{
		{step("lost", ""), `(id "lost")`},
		{step("lost", `"position":null,`), `(id "lost")`},
		{step("lost", `"position":[1,2],`), `(id "lost")`},
		{step("lost", `"position":{"x":1},`), `(id "lost")`},
		{step("lost", `"position":{"x":"1","y":2},`), `(id "lost")`},
		{good, `has the id "ok"`},
	} {
		steps := file(t, "bad.json")
		if err := os.WriteFile(steps, []byte(`{"nodes":[`+good+","+bad.step+`]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		r.fails(bad.want, "workflows", "import", steps)
		r.fails(bad.want, "workflows", "update", flowID, "--file", steps, "--yes")
	}
	r.wrote()

	r.mustRun(exported, "workflows", "import", "-", "--name", "Copy")
	r.mustRun("", "workflows", "import", consented, "--confirm-media-rights")
	r.mustRun("", "workflows", "update", flowID, "--name", "New")
	r.mustRun(exported, "workflows", "update", flowID, "--file", "-", "--yes")
	r.mustRun("", "workflows", "delete", "-y", flowID)
	r.wrote(
		`POST /api/workflows {"name":"Copy","nodes":[{"id":"n1","type":"prompt","position":{"x":0,"y":0},"data":{}}],"edges":[]}`,
		`POST /api/workflows {"nodes":[{"id":"n","type":"videoSwap","position":{"x":40,"y":-2.5},"data":{"consent":true}}],"edges":[]}`,
		"PATCH "+path+` {"name":"New"}`,
		"PATCH "+path+` {"nodes":[{"id":"n1","type":"prompt","position":{"x":0,"y":0},"data":{}}],"edges":[]}`,
		"DELETE "+path,
	)
}

func TestWorkflowUpdateSaysAppSettingsAreIgnored(t *testing.T) {
	const nodes = `"nodes":[{"id":"n1","type":"prompt","position":{"x":0,"y":0},"data":{}}],"edges":[]`
	path := "/api/workflows/" + flowID
	current := strings.Replace(flow, `"appConfig":null`, `"appConfig":{"title":"Old","fields":[1,2]}`, 1)
	for _, tt := range []struct {
		name, file string
		note       bool
	}{
		{"different", `{` + nodes + `,"appConfig":{"title":"New","fields":[1,2]}}`, true},
		{"same in another order", `{` + nodes + `,"appConfig":{ "fields": [1, 2], "title": "Old" }}`, false},
		{"null", `{` + nodes + `,"appConfig":null}`, false},
		{"none", `{` + nodes + `}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRecorder(t)
			r.on("GET "+path, 200, current)
			r.on("PATCH "+path, 200, current)
			out, errOut, err := r.run(tt.file, "workflows", "update", flowID, "--file", "-", "--yes")
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(out) != current {
				t.Errorf("stdout: %s", out)
			}
			if tt.note != strings.Contains(errOut, "app view settings") || !tt.note && errOut != "" {
				t.Errorf("stderr: %q", errOut)
			}
			r.wrote("PATCH " + path + ` {` + nodes + `}`)
		})
	}
}
