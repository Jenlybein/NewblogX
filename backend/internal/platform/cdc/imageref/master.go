package imageref

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
)

const (
	// masterFileName 使用独立文件名，避免与 river 的 master.yaml 冲突。
	masterFileName     = "image_ref_master.yaml"
	defaultPositionDir = "./var"
	envPositionDirKey  = "BLOGX_IMAGE_REF_DATA_DIR"
)

func resolvePositionDir() string {
	raw, ok := os.LookupEnv(envPositionDirKey)
	if !ok {
		return defaultPositionDir
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "-" || strings.EqualFold(trimmed, "none") {
		return ""
	}
	return trimmed
}

// masterInfo 持久化 image_ref_river 的 binlog 位点，避免每次重启触发全量 mysqldump。
type masterInfo struct {
	sync.RWMutex

	Name string `yaml:"bin_name"`
	Pos  uint32 `yaml:"bin_pos"`

	filePath     string
	lastSaveTime time.Time
	logger       *logrus.Logger
}

func loadMasterInfo(dataDir string, logger *logrus.Logger) (*masterInfo, error) {
	m := &masterInfo{logger: logger}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return m, nil
	}

	m.filePath = filepath.Join(dataDir, masterFileName)
	m.lastSaveTime = time.Now()

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	f, err := os.Open(m.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return nil, err
	}
	defer f.Close()

	if err := yaml.NewDecoder(f).Decode(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *masterInfo) Save(pos mysql.Position) error {
	return m.save(pos, false)
}

func (m *masterInfo) SaveForce(pos mysql.Position) error {
	return m.save(pos, true)
}

func (m *masterInfo) save(pos mysql.Position, force bool) error {
	if m == nil {
		return nil
	}
	m.Lock()
	defer m.Unlock()

	m.Name = pos.Name
	m.Pos = pos.Pos

	if m.filePath == "" {
		return nil
	}
	now := time.Now()
	if !force && now.Sub(m.lastSaveTime) < time.Second {
		return nil
	}

	m.lastSaveTime = now
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(m); err != nil {
		_ = enc.Close()
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}

	if err := writeFileAtomic(m.filePath, buf.Bytes(), 0o644); err != nil {
		if m.logger != nil {
			m.logger.Errorf("保存 ImageRef 位点文件失败: 文件=%s 错误=%v", m.filePath, err)
		}
		return err
	}
	return nil
}

func (m *masterInfo) Position() mysql.Position {
	if m == nil {
		return mysql.Position{}
	}
	m.RLock()
	defer m.RUnlock()
	return mysql.Position{Name: m.Name, Pos: m.Pos}
}

func (m *masterInfo) Close() error {
	if m == nil {
		return nil
	}
	pos := m.Position()
	if pos.Name == "" && pos.Pos == 0 {
		return nil
	}
	return m.SaveForce(pos)
}

func writeFileAtomic(filename string, data []byte, perm os.FileMode) error {
	dir, name := filepath.Dir(filename), filepath.Base(filename)
	f, err := os.CreateTemp(dir, name)
	if err != nil {
		return err
	}
	n, err := f.Write(data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(f.Name(), perm)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return os.Rename(f.Name(), filename)
}
