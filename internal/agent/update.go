package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

// ReleasePrefix is where agent binaries may come from. The hub chooses the
// version and sends the checksum, but cannot point an agent at an arbitrary
// binary: a compromised hub could otherwise run code as root on every host,
// even ones with container actions turned off.
const ReleasePrefix = "https://github.com/aljaz-h/mindon/releases/download/"

const maxBinary = 100 << 20

// SelfUpdate replaces the agent's own binary.
type SelfUpdate struct {
	Exe    string // path of the running binary
	Prefix string // allowed download URL prefix
	HTTP   *http.Client
	Exit   func() // called after a successful update, once the reply is sent
}

// NewSelfUpdate returns an updater for the running binary, or nil when the
// agent cannot update itself (in a container: pull the new image instead).
func NewSelfUpdate() *SelfUpdate {
	if selfContainerID() != "" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil
	}
	// The binary's folder must be writable to swap it atomically.
	f, err := os.CreateTemp(filepath.Dir(exe), ".mindon-agent-probe-*")
	if err != nil {
		return nil
	}
	f.Close()
	os.Remove(f.Name())
	return &SelfUpdate{Exe: exe, Prefix: ReleasePrefix, HTTP: &http.Client{Timeout: 5 * time.Minute},
		Exit: func() { time.Sleep(time.Second); os.Exit(0) }}
}

// EnableSelfUpdate lets the controller answer agent.update.
func (c *Controller) EnableSelfUpdate(u *SelfUpdate) { c.update = u }

func (u *SelfUpdate) apply(ctx context.Context, req protocol.AgentUpdate) error {
	if !strings.HasPrefix(req.URL, u.Prefix) {
		return fmt.Errorf("refusing to download from %q: only official releases are installed", req.URL)
	}
	if !newer(req.Version, version.Version) {
		return fmt.Errorf("version %s is not newer than %s", req.Version, version.Version)
	}
	want, err := hex.DecodeString(req.SHA256)
	if err != nil || len(want) != sha256.Size {
		return errors.New("invalid checksum")
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	hreq, err := http.NewRequestWithContext(dctx, http.MethodGet, req.URL, nil)
	if err != nil {
		return err
	}
	hreq.Header.Set("User-Agent", "mindon-agent/"+version.Version)
	resp, err := u.HTTP.Do(hreq)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download answered %s", resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(u.Exe), ".mindon-agent-new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxBinary+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if n > maxBinary {
		return errors.New("download too large")
	}
	if hex.EncodeToString(h.Sum(nil)) != hex.EncodeToString(want) {
		return errors.New("checksum mismatch: the download was not the expected file")
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	// The new binary must run on this machine before it replaces the old.
	vctx, vcancel := context.WithTimeout(ctx, 15*time.Second)
	defer vcancel()
	out, err := exec.CommandContext(vctx, tmp.Name(), "-version").Output()
	if err != nil || !strings.Contains(string(out), req.Version) {
		return fmt.Errorf("the new binary did not start (%v)", err)
	}
	if err := os.Rename(tmp.Name(), u.Exe); err != nil {
		return fmt.Errorf("replace binary: %w", err)
	}
	return nil
}

// newer compares MAJOR.MINOR.PATCH versions; a -suffix sorts first.
func newer(a, b string) bool {
	pa, sa := parseVersion(a)
	pb, sb := parseVersion(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return sa == "" && sb != ""
}

func parseVersion(v string) ([3]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	core, suffix, _ := strings.Cut(v, "-")
	var out [3]int
	for i, p := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out, suffix
}

func (c *Controller) selfUpdate(ctx context.Context, req protocol.AgentUpdate, reply Reply) {
	res := protocol.ActionResult{ID: req.ID}
	if c.update == nil {
		res.Error = "this agent cannot update itself (in Docker, pull the new image instead)"
		send(reply, protocol.TypeActionResult, res)
		return
	}
	if err := c.update.apply(ctx, req); err != nil {
		c.log.Warn("self-update failed", "version", req.Version, "err", err)
		res.Error = err.Error()
		send(reply, protocol.TypeActionResult, res)
		return
	}
	c.log.Info("self-update installed; restarting", "version", req.Version)
	res.OK, res.Message = true, "installed "+req.Version+"; restarting"
	send(reply, protocol.TypeActionResult, res)
	go c.update.Exit()
}
