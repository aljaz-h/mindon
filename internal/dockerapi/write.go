package dockerapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APIError is a non-2xx answer from the daemon.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

// IsNotFound reports whether err is a 404 from the daemon.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// do sends a request with an optional JSON body and decodes a JSON answer
// into out when out is non-nil. client picks the timeout behaviour.
func (c *Client) do(ctx context.Context, client *http.Client, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		return apiError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func apiError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var m struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	if msg == "" {
		msg = resp.Status
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}

// Start starts a container (no-op when already running).
func (c *Client) Start(ctx context.Context, id string) error {
	return c.do(ctx, c.stream, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil, nil)
}

// Stop stops a container, killing it after timeout.
func (c *Client) Stop(ctx context.Context, id string, timeout time.Duration) error {
	return c.do(ctx, c.stream, http.MethodPost, fmt.Sprintf("/containers/%s/stop?t=%d", url.PathEscape(id), int(timeout.Seconds())), nil, nil)
}

// Restart restarts a container.
func (c *Client) Restart(ctx context.Context, id string, timeout time.Duration) error {
	return c.do(ctx, c.stream, http.MethodPost, fmt.Sprintf("/containers/%s/restart?t=%d", url.PathEscape(id), int(timeout.Seconds())), nil, nil)
}

// Remove deletes a container; force also stops a running one.
func (c *Client) Remove(ctx context.Context, id string, force bool) error {
	return c.do(ctx, c.stream, http.MethodDelete, fmt.Sprintf("/containers/%s?force=%t", url.PathEscape(id), force), nil, nil)
}

// Rename renames a container.
func (c *Client) Rename(ctx context.Context, id, name string) error {
	return c.do(ctx, c.http, http.MethodPost, "/containers/"+url.PathEscape(id)+"/rename?name="+url.QueryEscape(name), nil, nil)
}

// InspectRaw returns the full inspect document, used to recreate a container
// with exactly the same settings.
func (c *Client) InspectRaw(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, c.http, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &out)
}

// Create creates a container and returns its id.
func (c *Client) Create(ctx context.Context, name string, body any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.do(ctx, c.http, http.MethodPost, "/containers/create?name="+url.QueryEscape(name), body, &out)
	return out.ID, err
}

// NetworkConnect attaches a container to a network.
func (c *Client) NetworkConnect(ctx context.Context, network, container string, endpoint any) error {
	body := map[string]any{"Container": container, "EndpointConfig": endpoint}
	return c.do(ctx, c.http, http.MethodPost, "/networks/"+url.PathEscape(network)+"/connect", body, nil)
}

// ImageID returns the id of a local image, or "" when it does not exist.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.do(ctx, c.http, http.MethodGet, "/images/"+ref+"/json", nil, &out)
	if IsNotFound(err) {
		return "", nil
	}
	return out.ID, err
}

// Pull downloads an image. The daemon streams progress as JSON lines and
// reports failures inside that stream, so every line is checked.
func (c *Client) Pull(ctx context.Context, ref string) error {
	image, tag := splitRef(ref)
	q := url.Values{"fromImage": {image}}
	if tag != "" {
		q.Set("tag", tag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return fmt.Errorf("docker pull %s: %w", ref, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return apiError(resp)
	}
	dec := json.NewDecoder(bufio.NewReader(resp.Body))
	for {
		var m struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&m); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("docker pull %s: %w", ref, err)
		}
		if m.Error != "" {
			return fmt.Errorf("pull %s: %s", ref, m.Error)
		}
	}
}

// splitRef splits "registry:5000/app:1.2" into image and tag, leaving digests
// (app@sha256:…) in the image part.
func splitRef(ref string) (string, string) {
	if strings.Contains(ref, "@") {
		return ref, ""
	}
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		return ref[:colon], ref[colon+1:]
	}
	return ref, "latest"
}

// LogsOptions selects which logs to stream.
type LogsOptions struct {
	Since  time.Time // zero for no lower bound
	Tail   int       // lines from the end; negative for all
	Follow bool
}

// Logs opens a container's log stream with timestamps. The caller must
// close the returned body. Use NewLogReader to split it into lines.
func (c *Client) Logs(ctx context.Context, id string, o LogsOptions) (io.ReadCloser, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}}
	if o.Follow {
		q.Set("follow", "1")
	}
	if o.Tail >= 0 {
		q.Set("tail", strconv.Itoa(o.Tail))
	} else {
		q.Set("tail", "all")
	}
	if !o.Since.IsZero() {
		q.Set("since", strconv.FormatFloat(float64(o.Since.UnixNano())/1e9, 'f', 3, 64))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker logs: %w", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, apiError(resp)
	}
	return resp.Body, nil
}

// Tag gives an image another name.
func (c *Client) Tag(ctx context.Context, image, repo, tag string) error {
	return c.do(ctx, c.http, http.MethodPost, "/images/"+image+"/tag?repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil, nil)
}

// RemoveImage deletes an image name.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.do(ctx, c.http, http.MethodDelete, "/images/"+ref, nil, nil)
}

// Commit saves a container's filesystem as a new image.
func (c *Client) Commit(ctx context.Context, container, repo, tag string) error {
	return c.do(ctx, c.stream, http.MethodPost, "/commit?container="+url.QueryEscape(container)+"&repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), map[string]any{}, nil)
}
