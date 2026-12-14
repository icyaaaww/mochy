//go:build darwin || linux

package wire

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/fake"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	msgwire "github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestDisableCloudSpaceCapabilitiesRoutesToolsAndRead verifies that setting
// Options.DisableCloudSpace turns off cloud space cleanly across capabilities,
// routes (/api/v1/cloud-space/* and /api/signed/cloud-space/*), tool
// registration, and Read of a space reference, while keeping local image
// reads via ImageStore working.
func TestDisableCloudSpaceCapabilitiesRoutesToolsAndRead(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProcWith(t, db, Options{DisableCloudSpace: true})

		// 1. /capabilities reports cloud_space: false (vs true when enabled).
		var caps struct {
			CloudSpace bool `json:"cloud_space"`
		}
		p.call(http.MethodGet, "/capabilities", nil, http.StatusOK, &caps)
		if caps.CloudSpace {
			t.Fatalf("capabilities.cloud_space = true with DisableCloudSpace, want false")
		}
		pOn := newCompatProcWith(t, db, Options{})
		pOn.call(http.MethodGet, "/capabilities", nil, http.StatusOK, &caps)
		if !caps.CloudSpace {
			t.Fatalf("capabilities.cloud_space = false by default, want true")
		}

		// 2. Cloud space API (compat + native) and signed upload routes are not mounted (404).
		for _, rt := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/cloud-space/files"},
			{http.MethodPost, "/api/v1/cloud-space/upload-plan"},
			{http.MethodGet, "/api/cloud-space/files"},
			{http.MethodPost, "/api/cloud-space/upload-plan"},
			{http.MethodPut, "/api/signed/cloud-space/any-grant"},
		} {
			if code, isFallback := fallback(t, p, rt.method, rt.path, ""); !isFallback {
				t.Fatalf("%s %s = %d with DisableCloudSpace, want fallback 404", rt.method, rt.path, code)
			}
		}
		// Unauthenticated signed route must not hit cloudspace.Signed (would be 400);
		// falling through to /api/ Rest middleware returns 401.
		unauthReq, err := http.NewRequestWithContext(t.Context(), http.MethodPut, p.srv.URL+"/api/signed/cloud-space/any-grant", nil)
		if err != nil {
			t.Fatal(err)
		}
		unauthResp, err := testClient.Do(unauthReq)
		if err != nil {
			t.Fatal(err)
		}
		unauthResp.Body.Close()
		if unauthResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated PUT /api/signed/cloud-space/any-grant = %d, want 401 (unmounted)", unauthResp.StatusCode)
		}

		// 2b. Unmeasured attachment presign (used by the web composer) still
		// succeeds with 200 OK when DisableCloudSpace is set (no 400 fallback).
		var preResp struct {
			UploadURL string `json:"upload_url"`
			S3Key     string `json:"s3_key"`
		}
		p.call(http.MethodPost, "/api/v1/files/presign-upload", map[string]string{
			"filename":     "pic.png",
			"content_type": "image/png",
		}, http.StatusOK, &preResp)
		if preResp.UploadURL == "" || preResp.S3Key == "" {
			t.Fatalf("presign-upload with DisableCloudSpace = %+v, want upload_url and s3_key", preResp)
		}

		// 3. GET /api/tools and GET /api/v1/registry/tools omit all cloud tools and s3 group.
		var toolsResp struct {
			Tools []toolsapp.ToolEntry `json:"tools"`
		}
		p.call(http.MethodGet, "/api/tools", nil, http.StatusOK, &toolsResp)
		registered := map[string]bool{}
		for _, e := range toolsResp.Tools {
			registered[e.Name] = true
		}
		for _, omitted := range []string{
			toolsdomain.ToolCloudPull, toolsdomain.ToolCloudPush, toolsdomain.ToolCloudTree,
			toolsdomain.ToolGetDownloadURL, toolsdomain.ToolGetObjectInfo,
		} {
			if registered[omitted] {
				t.Errorf("GET /api/tools still registered cloud tool %q with DisableCloudSpace", omitted)
			}
		}
		if !registered[toolsapp.ToolReadFile] {
			t.Errorf("GET /api/tools missing Read with DisableCloudSpace")
		}
		var regResp struct {
			Tools []string `json:"tools"`
		}
		p.call(http.MethodGet, "/api/v1/registry/tools", nil, http.StatusOK, &regResp)
		if slices.Contains(regResp.Tools, "s3") {
			t.Fatalf("/api/v1/registry/tools = %v, should omit s3 when DisableCloudSpace", regResp.Tools)
		}

		// 4. Read of a space reference is refused, a retired files:// one names
		// the form to use, and Read("pic.png") succeeds via ImageStore.
		s, scope := toolStack(t, db, Options{DisableCloudSpace: true})
		w := scope.World
		target, err := w.FS().Resolve(t.Context(), "pic.png")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target.Path, tinyPNG(t), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct{ path, want string }{
			{"space:/notes/a.txt", "cloud space is not available"},
			{"space:/", "cloud space is not available"},
			{"files://notes/a.txt", "use space:/notes/a.txt"},
		} {
			o, err := s.Tools.Execute(t.Context(), toolrt.Invocation{
				Scope: scope, Name: toolsapp.ToolReadFile, Args: `{"file_path":"` + c.path + `"}`,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !o.IsError || len(o.Result.Parts) == 0 || !strings.Contains(o.Result.Parts[0].Text, c.want) {
				t.Fatalf("Read(%s) = %+v (isErr=%v), want %q", c.path, o.Result, o.IsError, c.want)
			}
		}
		oImg, err := s.Tools.Execute(t.Context(), toolrt.Invocation{
			Scope: scope, Name: toolsapp.ToolReadFile, Args: `{"file_path":"pic.png"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if oImg.IsError || !slices.ContainsFunc(oImg.Result.Parts, func(pt schema.ToolOutputPart) bool {
			key, ok := msg.ToolBlobKey(pt)
			return pt.Type == schema.ToolPartTypeImage && pt.Image != nil && pt.Image.URL == nil && ok && key != ""
		}) {
			t.Fatalf("Read(pic.png) with DisableCloudSpace = %+v (isErr=%v), want stored image part", oImg.Result, oImg.IsError)
		}
	})
}

// toolStack is a stack built with opt and a tool scope of owner o1 on a
// fake World, in the agent mode with the fs group on.
func toolStack(t *testing.T, db store.DB, opt Options) (*stack, toolrt.Scope) {
	t.Helper()
	plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "compat-root")
	s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), opt, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := RegisterKinds(s.Kinds, s.Jobs, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.releaseBlob)
	fb := fake.NewBackend(t.TempDir())
	ref, err := fb.New().Ensure(t.Context(), "w", execenv.Spec{Owner: "o1", Label: "t"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := fb.New().Open(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	pos := tool.Pos{Path: "t", Round: 1}
	return s, toolrt.Scope{
		Owner: "o1", Run: "r1", RunExec: "x1", Branch: "b1",
		Exec: kernel.DeriveExecID("x1", pos), Pos: pos,
		Selection: tool.Selection{Mode: "agent", Groups: []string{toolsapp.GroupFS}},
		World:     w,
	}
}

// With the cloud space off, a chat attachment still uploads through the
// presigned PUT and reaches the model with the message.
func TestDisableCloudSpaceKeepsChatAttachments(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{"a dot"}})
		p := newCompatProcWith(t, db, Options{DisableCloudSpace: true})
		p.start()
		p.configureModel(up, []string{"text", "image"})
		data := testPNG(t, 120)
		var pre struct {
			UploadURL string `json:"upload_url"`
			S3Key     string `json:"s3_key"`
		}
		p.call(http.MethodPost, filesAPI+"presign-upload", map[string]any{"filename": "dot.png", "content_type": "image/png"}, http.StatusOK, &pre)
		put, err := http.NewRequestWithContext(t.Context(), http.MethodPut, p.srv.URL+pre.UploadURL, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		put.Header.Set("Content-Type", "image/png")
		p.do(put, http.StatusCreated, nil)

		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.imageChat("run-img", "what is it", s3Part(pre.S3Key)))).rest()
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("chat ended %v (%v)", end.ev, types(fs))
		}
		want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		if urls := dataURLs(t, up); len(urls) != 1 || urls[0] != want {
			t.Fatalf("upstream image URLs = %.80q, want the attachment inline", urls)
		}
	})
}

// Read of a space reference reads the owner's space by path, never an
// attachment key: the key of a stored chat image is no space path.
func TestReadSpaceReferenceReadsSpacePathsOnly(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		s, scope := toolStack(t, db, Options{})
		p, err := filesdomain.ParsePath("docs/a b#1.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Files.Space.Put(t.Context(), "o1", p, []byte("space body\n"), "text/markdown", nil); err != nil {
			t.Fatal(err)
		}
		key, err := s.Files.Keys.PutImage(t.Context(), "o1", "image/png", bytes.NewReader(tinyPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			path    string
			isError bool
			want    string
		}{
			{"space:/docs/a b%231.md", false, "1\tspace body"},
			{"space:/" + key, true, "File does not exist"},
		} {
			o, err := s.Tools.Execute(t.Context(), toolrt.Invocation{
				Scope: scope, Name: toolsapp.ToolReadFile, Args: `{"file_path":"` + c.path + `"}`,
			})
			if err != nil {
				t.Fatal(err)
			}
			if o.IsError != c.isError || len(o.Result.Parts) == 0 || !strings.Contains(o.Result.Parts[0].Text, c.want) {
				t.Fatalf("Read(%s) = %+v (isErr=%v), want %q", c.path, o.Result, o.IsError, c.want)
			}
		}
	})
}

// TestCompatChatContextStateAndHistoryInstructionsHash verifies that a live
// chat run streams the AG-UI CUSTOM context_state event and GET /api/v1/sessions/{id}
// exposes the matching instructions_hash.
func TestCompatChatContextStateAndHistoryInstructionsHash(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hello"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)

		r := p.send(p.chat("run-ctx", "", "hi"))
		var gotHash string
		for _, f := range r.frames {
			if f.typ() == "CUSTOM" && f.ev["name"] == "context_state" {
				b, err := json.Marshal(f.ev["value"])
				if err != nil {
					t.Fatal(err)
				}
				var cs struct {
					InstructionsHash string `json:"instructions_hash"`
				}
				if err := json.Unmarshal(b, &cs); err != nil {
					t.Fatal(err)
				}
				gotHash = cs.InstructionsHash
			}
		}
		wantHash := msgwire.InstructionsHash("test")
		if r.session == "" {
			t.Fatalf("missing RUN_STARTED sessionId in frames")
		}
		if gotHash != wantHash {
			t.Fatalf("SSE context_state instructions_hash = %q, want %q", gotHash, wantHash)
		}
		var hist struct {
			InstructionsHash string `json:"instructions_hash"`
		}
		p.call(http.MethodGet, "/api/v1/sessions/"+r.session, nil, http.StatusOK, &hist)
		if hist.InstructionsHash != wantHash {
			t.Fatalf("GET /api/v1/sessions/%s instructions_hash = %q, want %q", r.session, hist.InstructionsHash, wantHash)
		}
		var nativeHist struct {
			InstructionsHash string `json:"instructions_hash"`
		}
		p.call(http.MethodGet, "/api/branches/"+r.session+"/history", nil, http.StatusOK, &nativeHist)
		if nativeHist.InstructionsHash != wantHash {
			t.Fatalf("GET /api/branches/%s/history instructions_hash = %q, want %q", r.session, nativeHist.InstructionsHash, wantHash)
		}
		var nativeMsgs struct {
			InstructionsHash string `json:"instructions_hash"`
		}
		p.call(http.MethodGet, "/api/branches/"+r.session+"/messages", nil, http.StatusOK, &nativeMsgs)
		if nativeMsgs.InstructionsHash != wantHash {
			t.Fatalf("GET /api/branches/%s/messages instructions_hash = %q, want %q", r.session, nativeMsgs.InstructionsHash, wantHash)
		}
	})
}
