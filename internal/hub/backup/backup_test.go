package backup

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

func newService(t *testing.T) (*Service, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "mindon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.New([]byte("0123456789abcdef0123456789abcdef"))
	return New(st, box, dir, slog.New(slog.NewTextHandler(io.Discard, nil))), st, dir
}

func TestFolderBackupPruneAndRestore(t *testing.T) {
	ctx := context.Background()
	svc, st, dir := newService(t)
	if _, err := st.CreateFirstAdmin(ctx, "a@example.com", "a@example.com", "", "hash"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "backups")
	if _, err := svc.Save(ctx, Settings{Enabled: true, EveryHours: 24, Keep: 2, Target: "folder", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(folder, 0o750)
	os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("not ours"), 0o600)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 4 {
		svc.now = func() time.Time { return base.Add(time.Duration(i) * time.Hour) }
		run, err := svc.RunNow(ctx)
		if err != nil || !run.OK || run.Size == 0 {
			t.Fatalf("run %d: %+v %v", i, run, err)
		}
	}
	entries, _ := os.ReadDir(folder)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	want := []string{"mindon-20260101-020000.db.gz", "mindon-20260101-030000.db.gz", "notes.txt"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("folder: %v", names)
	}
	hist, _ := st.Backups(ctx, 10)
	if len(hist) != 4 || !hist[0].OK {
		t.Fatalf("history: %+v", hist)
	}

	// Restore: stage the gzip file, then apply it in place of a database
	// that has since changed.
	f, _ := os.Open(filepath.Join(folder, want[1]))
	defer f.Close()
	if err := StageRestore(ctx, dir, f); err != nil {
		t.Fatal(err)
	}
	st.CreateUser(ctx, store.User{Email: "later@example.com", Role: "viewer", PasswordHash: "x"})
	st.Close()
	db := filepath.Join(dir, "mindon.db")
	ok, err := ApplyPending(dir, db, base)
	if err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	st2, err := store.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if n, _ := st2.CountUsers(ctx); n != 1 {
		t.Fatalf("restored users: %d", n)
	}
	if _, err := os.Stat(db + ".before-restore-20260101-000000"); err != nil {
		t.Fatalf("old database not kept: %v", err)
	}
	if ok, _ := ApplyPending(dir, db, base); ok {
		t.Fatal("restore applied twice")
	}
}

func TestStageRestoreRejects(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := StageRestore(ctx, dir, strings.NewReader("hello, not a database")); err != ErrNotBackup {
		t.Fatalf("text: %v", err)
	}
	// A SQLite file that is not ours.
	other := filepath.Join(dir, "other.db")
	st, _ := store.Open(ctx, other)
	st.W.Exec(`DROP TABLE schema_migrations`)
	st.Close()
	b, _ := os.ReadFile(other)
	if err := StageRestore(ctx, dir, bytes.NewReader(b)); err == nil {
		t.Fatal("foreign sqlite accepted")
	}
	// From a newer Mindon.
	st, _ = store.Open(ctx, other+"2")
	st.W.Exec(`INSERT INTO schema_migrations VALUES ('9999_future', 0)`)
	st.Close()
	b, _ = os.ReadFile(other + "2")
	if err := StageRestore(ctx, dir, bytes.NewReader(b)); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("newer schema: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, PendingName)); err == nil {
		t.Fatal("rejected upload was staged")
	}
}

// fakeS3 keeps objects in memory and checks that requests are signed.
type fakeS3 struct {
	mu   sync.Mutex
	objs map[string][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", 403)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/bkt/")
	switch r.Method {
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.objs[key] = b
	case http.MethodDelete:
		delete(f.objs, key)
		w.WriteHeader(204)
	case http.MethodGet:
		type obj struct{ Key string }
		var res struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []obj
		}
		for k := range f.objs {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				res.Contents = append(res.Contents, obj{k})
			}
		}
		_ = xml.NewEncoder(w).Encode(res)
	}
}

func TestS3BackupAndPrune(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newService(t)
	fake := &fakeS3{objs: map[string][]byte{"mindon/other.txt": []byte("x")}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	set, err := svc.Save(ctx, Settings{EveryHours: 24, Keep: 1, Target: "s3", S3: S3{Endpoint: srv.URL, Bucket: "bkt", Prefix: "mindon", AccessKey: "AK", SecretKey: "SK", PathStyle: true}})
	if err != nil {
		t.Fatal(err)
	}
	if set.S3.SecretKey == "SK" || !strings.HasPrefix(set.S3.SecretKey, "v1:") {
		t.Fatalf("secret stored in clear: %q", set.S3.SecretKey)
	}
	// Saving again without the secret keeps it.
	if _, err := svc.Save(ctx, Settings{EveryHours: 12, Keep: 1, Target: "s3", S3: S3{Endpoint: srv.URL, Bucket: "bkt", Prefix: "mindon", AccessKey: "AK", PathStyle: true}}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		svc.now = func() time.Time { return time.Date(2026, 1, 1, i, 0, 0, 0, time.UTC) }
		if run, err := svc.RunNow(ctx); err != nil {
			t.Fatalf("s3 run: %+v %v", run, err)
		}
	}
	if len(fake.objs) != 2 || fake.objs["mindon/mindon-20260101-010000.db.gz"] == nil || fake.objs["mindon/other.txt"] == nil {
		t.Fatalf("bucket: %v", keys(fake.objs))
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
