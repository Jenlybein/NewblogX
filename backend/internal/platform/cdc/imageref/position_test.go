package imageref

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"myblogx/conf"
	"myblogx/internal/platform/cdc/canalbase"

	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
	"github.com/sirupsen/logrus"
)

func TestMasterPositionSaveReloadAndGracefulShutdown(t *testing.T) {
	dir := t.TempDir()
	m, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo: %v", err)
	}
	if pos := m.Position(); pos.Name != "" || pos.Pos != 0 {
		t.Fatalf("fresh MasterInfo should be empty, got %+v", pos)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		ctx:           ctx,
		cancel:        cancel,
		master:        m,
		syncCh:        make(chan posSaver, 16),
		flushInterval: time.Hour,
	}
	h := &eventHandler{river: r}

	r.wg.Add(1)
	go r.syncLoop()

	want := mysql.Position{Name: "mysql-bin.000042", Pos: 8888}
	if err := h.OnXID(nil, want); err != nil {
		t.Fatalf("OnXID: %v", err)
	}
	time.Sleep(15 * time.Millisecond)

	// Graceful shutdown must flush pending position to image_ref_master.yaml.
	r.cancel()
	r.wg.Wait()

	masterFile := filepath.Join(dir, masterFileName)
	if _, err := os.Stat(masterFile); err != nil {
		t.Fatalf("expected %s on disk: %v", masterFile, err)
	}

	reloaded, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("reload MasterInfo: %v", err)
	}
	if got := reloaded.Position(); got != want {
		t.Fatalf("reloaded position mismatch: got=%+v want=%+v", got, want)
	}

	// Verify OnRotate triggers immediate force save without needing shutdown.
	ctx2, cancel2 := context.WithCancel(context.Background())
	r2 := &River{
		ctx:           ctx2,
		cancel:        cancel2,
		master:        reloaded,
		syncCh:        make(chan posSaver, 16),
		flushInterval: time.Hour,
	}
	h2 := &eventHandler{river: r2}
	r2.wg.Add(1)
	go r2.syncLoop()
	defer func() {
		r2.cancel()
		r2.wg.Wait()
	}()

	rotWant := mysql.Position{Name: "mysql-bin.000043", Pos: 4}
	if err := h2.OnRotate(nil, &replication.RotateEvent{
		NextLogName: []byte(rotWant.Name),
		Position:    uint64(rotWant.Pos),
	}); err != nil {
		t.Fatalf("OnRotate: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		check, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
		if err == nil && check.Position() == rotWant {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	check, _ := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	t.Fatalf("OnRotate did not persist immediately: got=%+v want=%+v", check.Position(), rotWant)
}

// TestOnPosSyncedPersistsColdStartDumpPosition verifies that cold-start mysqldump
// positions delivered via OnPosSynced(..., force=true) are persisted to image_ref_master.yaml
// immediately and survive reload even when zero subsequent binlog writes occur before restart.
func TestOnPosSyncedPersistsColdStartDumpPosition(t *testing.T) {
	dir := t.TempDir()
	m, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	if err != nil {
		t.Fatalf("LoadMasterInfo: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &River{
		ctx:           ctx,
		cancel:        cancel,
		master:        m,
		syncCh:        make(chan posSaver, 16),
		flushInterval: time.Hour,
	}
	h := &eventHandler{river: r}

	r.wg.Add(1)
	go r.syncLoop()
	defer func() {
		r.cancel()
		r.wg.Wait()
	}()

	// Empty position must be ignored and never clobber disk state.
	if err := h.OnPosSynced(nil, mysql.Position{}, nil, true); err != nil {
		t.Fatalf("OnPosSynced empty: %v", err)
	}

	dumpPos := mysql.Position{Name: "mysql-bin.000007", Pos: 1940}
	if err := h.OnPosSynced(nil, dumpPos, nil, true); err != nil {
		t.Fatalf("OnPosSynced cold-start: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		reloaded, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
		if err == nil && reloaded.Position() == dumpPos {
			// Verify non-forced OnPosSynced also advances pending position and flushes on shutdown.
			nextPos := mysql.Position{Name: "mysql-bin.000007", Pos: 2048}
			if err := h.OnPosSynced(nil, nextPos, nil, false); err != nil {
				t.Fatalf("OnPosSynced non-force: %v", err)
			}
			time.Sleep(15 * time.Millisecond)
			r.cancel()
			r.wg.Wait()

			afterShutdown, err := canalbase.LoadMasterInfo(dir, masterFileName, nil)
			if err != nil {
				t.Fatalf("reload after shutdown: %v", err)
			}
			if got := afterShutdown.Position(); got != nextPos {
				t.Fatalf("position after non-force OnPosSynced + shutdown: got=%+v want=%+v", got, nextPos)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	reloaded, _ := canalbase.LoadMasterInfo(dir, masterFileName, nil)
	t.Fatalf("OnPosSynced(force=true) did not persist cold-start dump position: got=%+v want=%+v",
		reloaded.Position(), dumpPos)
}

// TestNewRiverUsesConfigDataDir ensures ImageRefRiver reads DataDir strictly from conf.ImageRefRiver
// (process config) rather than ad-hoc environment variables.
func TestNewRiverUsesConfigDataDir(t *testing.T) {
	dir := t.TempDir()
	// Place invalid YAML in cfg.DataDir/image_ref_master.yaml; NewRiver must load
	// from cfg.DataDir before dialing MySQL and surface the YAML parse error.
	if err := os.WriteFile(filepath.Join(dir, masterFileName), []byte(":\n:\n"), 0o644); err != nil {
		t.Fatalf("seed corrupt master file: %v", err)
	}
	t.Setenv("BLOGX_IMAGE_REF_DATA_DIR", t.TempDir())

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	_, err := NewRiver(conf.ImageRefRiver{
		DataDir:  dir,
		Schema:   "blogx",
		Flavor:   "mysql",
		ServerID: 201,
		Mysql: conf.RiverMysql{
			Addr: "127.0.0.1:1",
		},
	}, func() conf.QiNiu { return conf.QiNiu{} }, logger, nil)
	if err == nil {
		t.Fatal("expected NewRiver to fail on corrupt image_ref_master.yaml in cfg.DataDir")
	}
	if _, statErr := os.Stat(filepath.Join(os.Getenv("BLOGX_IMAGE_REF_DATA_DIR"), masterFileName)); !os.IsNotExist(statErr) {
		t.Fatalf("NewRiver must ignore BLOGX_IMAGE_REF_DATA_DIR, stat err=%v", statErr)
	}
}

func TestParseMarkdownImageURLsFastPaths(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{"empty", "   ", nil},
		{"no_images", "# Title\nPlain text without any images.", nil},
		{"markdown_only", "![a](https://cdn.example.com/1.png) text ![b](/2.png)", []string{"https://cdn.example.com/1.png", "/2.png"}},
		{"html_upper_only", `<p><IMG SRC="https://cdn.example.com/3.webp" alt="x"></p>`, []string{"https://cdn.example.com/3.webp"}},
		{"html_mixed_single_quote", `<ImG class="x" src='/4.jpg'>`, []string{"/4.jpg"}},
		{"both", "![m](/m.png)\n<img src=\"/h.png\"/>", []string{"/m.png", "/h.png"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseMarkdownImageURLs(tc.content)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseMarkdownImageURLs(%q) = %#v, want %#v", tc.content, got, tc.want)
			}
		})
	}
}
