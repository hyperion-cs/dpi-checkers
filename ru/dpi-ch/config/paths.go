package config

import (
	"os"
	"path/filepath"
	"runtime"
)

const defConfigFilename = "config.yaml"

// ResolvePath cleans an absolute path or joins a relative path onto dir.
func ResolvePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func (cfg *Config) DataPath(name string) string {
	return ResolvePath(cfg.DataDir, name)
}

func (cfg *Config) resolvePaths(configDir string) error {
	if cfg.DataDir == "" {
		var err error
		cfg.DataDir, err = defaultDataDir()
		if err != nil {
			return err
		}
	} else {
		cfg.DataDir = ResolvePath(configDir, cfg.DataDir)
	}
	for _, field := range []*string{
		&cfg.InetUtil.KeyLogPath,
		&cfg.InetLookupGeoliteCsv.Asn,
		&cfg.InetLookupGeoliteCsv.Region,
		&cfg.InetLookupGeoliteCsv.Names,
	} {
		if *field != "" {
			*field = ResolvePath(configDir, *field)
		}
	}
	return nil
}

func defaultConfigPath() (string, error) {
	return defaultAppPath("XDG_CONFIG_HOME", ".config", defConfigFilename, os.UserConfigDir)
}

func defaultDataDir() (string, error) {
	return defaultAppPath("XDG_DATA_HOME", ".local/share", "", os.UserCacheDir)
}

func defaultAppPath(xdgVar, xdgFallback, leaf string, winDir func() (string, error)) (string, error) {
	var (
		root   string
		suffix string
		err    error
	)
	switch runtime.GOOS {
	case "darwin":
		root, err = os.UserConfigDir()
		if leaf == "" {
			suffix = "data"
		}
	case "windows":
		root, err = winDir()
		if leaf == "" {
			suffix = "data"
		}
	default:
		if dir := os.Getenv(xdgVar); filepath.IsAbs(dir) {
			root = filepath.Clean(dir)
		} else if home, homeErr := os.UserHomeDir(); homeErr != nil {
			err = homeErr
		} else {
			root = filepath.Join(home, xdgFallback)
		}
	}
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(root, "dpich", suffix, leaf))
}
