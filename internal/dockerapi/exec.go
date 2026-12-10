package dockerapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
)

// ExecConfig describes a command to run inside a container.
type ExecConfig struct {
	Cmd []string
	Env []string
	Tty bool
}

// ExecCreate prepares a command and returns the exec id.
func (c *Client) ExecCreate(ctx context.Context, container string, cfg ExecConfig) (string, error) {
	body := map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true,
		"Tty": cfg.Tty, "Cmd": cfg.Cmd, "Env": cfg.Env,
	}
	var out struct {
		ID string `json:"Id"`
	}
	err := c.do(ctx, c.http, http.MethodPost, "/containers/"+url.PathEscape(container)+"/exec", body, &out)
	return out.ID, err
}

// ExecConn is the raw, bidirectional stream of a started exec.
type ExecConn struct {
	net.Conn
	r *bufio.Reader
}

// Read reads output (raw for TTY execs).
func (e *ExecConn) Read(p []byte) (int, error) { return e.r.Read(p) }

// CloseWrite signals end of input where the connection supports it.
func (e *ExecConn) CloseWrite() error {
	if cw, ok := e.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// ExecStart starts an exec and hijacks the HTTP connection, which then
// carries stdin one way and output the other.
func (c *Client) ExecStart(ctx context.Context, id string, tty bool) (*ExecConn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		return nil, fmt.Errorf("dial docker: %w", err)
	}
	body, _ := json.Marshal(map[string]any{"Detach": false, "Tty": tty})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/exec/"+url.PathEscape(id)+"/start", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("exec start: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("exec start: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		err := apiError(resp)
		conn.Close()
		return nil, err
	}
	return &ExecConn{Conn: conn, r: br}, nil
}

// ExecResize sets the TTY size of a running exec.
func (c *Client) ExecResize(ctx context.Context, id string, cols, rows int) error {
	return c.do(ctx, c.http, http.MethodPost, fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", url.PathEscape(id), rows, cols), nil, nil)
}

// ExecExitCode returns the exit code of a finished exec.
func (c *Client) ExecExitCode(ctx context.Context, id string) (int, error) {
	var out struct {
		ExitCode int  `json:"ExitCode"`
		Running  bool `json:"Running"`
	}
	err := c.do(ctx, c.http, http.MethodGet, "/exec/"+url.PathEscape(id)+"/json", nil, &out)
	return out.ExitCode, err
}

var _ io.ReadWriteCloser = (*ExecConn)(nil)
