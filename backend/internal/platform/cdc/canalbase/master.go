package canalbase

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

// MasterInfo 持久化 canal 同步的 MySQL binlog 位点，避免每次重启触发全量 mysqldump。
// river 与 imageref 共用同一套实现，通过不同的文件名隔离各自位点。
type MasterInfo struct {
	sync.RWMutex

	Name string `yaml:"bin_name"` // binlog 文件名
	Pos  uint32 `yaml:"bin_pos"`  // binlog 位置

	filePath     string    // 位点文件完整路径（空串表示仅内存维护）
	lastSaveTime time.Time // 最后落盘时间（用于非强制保存的 1s 节流）
	logger       *logrus.Logger
}

// LoadMasterInfo 从 dataDir/filename 加载历史位点；dataDir 为空时仅在内存维护不落盘。
func LoadMasterInfo(dataDir, filename string, logger *logrus.Logger) (*MasterInfo, error) {
	m := &MasterInfo{logger: logger}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return m, nil
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "master.yaml"
	}

	m.filePath = filepath.Join(dataDir, filename)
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

// Save 保存 MySQL 位点到文件（带 1s 落盘节流）。
func (m *MasterInfo) Save(pos mysql.Position) error {
	return m.save(pos, false)
}

// SaveForce 立即将 MySQL 位点原子落盘（绕过 1s 节流，用于 rotate/DDL/定时刷盘与优雅停机）。
func (m *MasterInfo) SaveForce(pos mysql.Position) error {
	return m.save(pos, true)
}

func (m *MasterInfo) save(pos mysql.Position, force bool) error {
	if m == nil {
		return nil
	}
	if m.logger != nil {
		m.logger.Debugf("保存同步位点: %s", pos)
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

	if err := WriteFileAtomic(m.filePath, buf.Bytes(), 0o644); err != nil {
		if m.logger != nil {
			m.logger.Errorf("保存 Canal 主库位点文件失败: 文件=%s 错误=%v", m.filePath, err)
		}
		return err
	}
	return nil
}

// Position 返回当前内存中的 MySQL 位点。
func (m *MasterInfo) Position() mysql.Position {
	if m == nil {
		return mysql.Position{}
	}
	m.RLock()
	defer m.RUnlock()
	return mysql.Position{
		Name: m.Name,
		Pos:  m.Pos,
	}
}

// Close 关闭位点管理器，强制落盘当前非空位点。
func (m *MasterInfo) Close() error {
	if m == nil {
		return nil
	}
	pos := m.Position()
	if pos.Name == "" && pos.Pos == 0 {
		return nil
	}
	return m.SaveForce(pos)
}

// WriteFileAtomic 通过同目录临时文件 + fsync + rename 实现原子落盘，避免崩溃留下半截 YAML。
func WriteFileAtomic(filename string, data []byte, perm os.FileMode) error {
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
