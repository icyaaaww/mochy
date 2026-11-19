package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// request sends one request; a transport failure is status 0 with a fixed
// body, so the record does not depend on ports or error wording.
func request(ctx context.Context, method, url, contentType string, body []byte, auth func(*http.Request)) (int, any) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return 0, "bad request"
	}
	req.Header.Set("Content-Type", contentType)
	auth(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "connection failed"
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, decodeBody(raw)
}

func (x *executor) send(proc, method, path string, body any) (int, any, error) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(x.vars.expandAny(body))
	}
	return x.sendRaw(proc, method, path, "application/json", raw)
}

func (x *executor) sendRaw(proc, method, path, contentType string, body []byte) (int, any, error) {
	base, err := x.sys.BaseURL(proc)
	if err != nil {
		return 0, nil, err
	}
	status, resp := request(x.ctx, method, base+x.vars.expand(path), contentType, body,
		func(r *http.Request) { x.sys.Auth(proc, r) })
	return status, resp, nil
}

// multipartBody is a form holding the one file.
func multipartBody(m *scenario.Multipart) (string, []byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, m.Field, m.Filename))
	h.Set("Content-Type", m.ContentType)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", nil, err
	}
	if _, err := part.Write(m.Bytes); err != nil {
		return "", nil, err
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return w.FormDataContentType(), buf.Bytes(), nil
}

func (x *executor) http(st scenario.HTTP) error {
	var status int
	var body any
	var err error
	if st.Multipart != nil {
		ct, raw, merr := multipartBody(st.Multipart)
		if merr != nil {
			return merr
		}
		status, body, err = x.sendRaw(st.Proc, st.Method, st.Path, ct, raw)
	} else {
		status, body, err = x.send(st.Proc, st.Method, st.Path, st.Body)
	}
	if err != nil {
		return err
	}
	x.vars.save(body, st.Save)
	x.tr.HTTP = append(x.tr.HTTP, scenario.HTTPFrame{Step: st.Name, Method: st.Method, Path: st.Path, Status: status, Body: body})
	return nil
}

// poll records the last response and whether the field reached Want and
// every device in st.Feeds shows the list that response holds; the devices
// still behind it are named when they are not.
func (x *executor) poll(i int, st scenario.Poll) error {
	deadline := time.Now().Add(timeoutOr(st.Timeout, time.Minute))
	var status int
	var body any
	var lagging []view
	matched := false
	for {
		lagging = nil
		views, err := x.views(st.Feeds)
		if err != nil {
			return err
		}
		if status, body, err = x.send(st.Proc, http.MethodGet, st.Path, nil); err != nil {
			return err
		}
		v, ok := lookup(body, x.vars.expand(st.Field))
		if hit := st.Absent && !ok || !st.Absent && ok && text(v) == text(st.Want); hit {
			if lagging = behind(views, body); len(lagging) == 0 {
				matched = true
				break
			}
		}
		if len(views) == 0 {
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		// What the poll waits for is a change, and a change reaches every
		// device as a frame: the next frame of a device behind the list, or
		// of the first one while the field has not got there.
		next := views[0]
		if len(lagging) > 0 {
			next = lagging[0]
		}
		if !next.grew(deadline) {
			break
		}
	}
	x.vars.save(body, st.Save)
	x.tr.HTTP = append(x.tr.HTTP, scenario.HTTPFrame{Step: st.Name, Method: http.MethodGet, Path: st.Path, Status: status, Body: body})
	result := map[string]any{"matched": matched}
	if len(lagging) > 0 && !matched {
		names := make([]any, len(lagging))
		for i, l := range lagging {
			names[i] = l.name
		}
		result["behind"] = names
	}
	x.record(i, "poll "+st.Name, result)
	return nil
}
