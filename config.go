package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type AppConfig struct {
	DataDir        string `json:"data_dir,omitempty"`
	Homepage       string `json:"homepage,omitempty"`
	ListenAddr     string `json:"listen_addr,omitempty"`
	StartMinimized bool   `json:"start_minimized,omitempty"`
	FTPEnabled     bool   `json:"ftp_enabled,omitempty"`
	FTPAddr        string `json:"ftp_addr,omitempty"`
	FTPAuth        string `json:"ftp_auth,omitempty"`
	TFTPEnabled    bool   `json:"tftp_enabled,omitempty"`
	TFTPAddr       string `json:"tftp_addr,omitempty"`
}

func loadAppConfig(path string) AppConfig {
	var cfg AppConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	return cfg
}

func saveAppConfig(path string, cfg AppConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Fallback for Windows if rename over existing file fails.
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}
