package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type SessionLink struct {
	Address      string `json:"address"`
	ServerName   string `json:"server_name,omitempty"`
	CACertFile   string `json:"ca_cert_file,omitempty"`
	LinkID       string `json:"link_id"`
	RemotePath   string `json:"remote_path"`
	BundleSHA256 string `json:"bundle_sha256,omitempty"`
}

func (l SessionLink) Validate() error {
	if strings.TrimSpace(l.Address) == "" {
		return errors.New("remote: o endereço do link de sessão é obrigatório")
	}
	if strings.TrimSpace(l.LinkID) == "" {
		return errors.New("remote: o id do link de sessão é obrigatório")
	}
	if strings.TrimSpace(l.RemotePath) == "" {
		return errors.New("remote: o caminho remoto do link de sessão é obrigatório")
	}
	return nil
}

func (l SessionLink) Save(path string) error {
	if err := l.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, append(data, '\n'), 0o600)
}

func LoadSessionLink(path string) (*SessionLink, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l SessionLink
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("remote: decodificar link de sessão: %w", err)
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &l, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".link-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
