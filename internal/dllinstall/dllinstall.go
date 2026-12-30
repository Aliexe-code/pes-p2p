// Package dllinstall installs/restores the dinput8 proxy DLL in
// the PES 2013 game folder (ADR-0003). Existing patch DLL is
// chained, never deleted; restore returns the folder as found.
package dllinstall

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

const (
	ProxyName  = "dinput8.dll"
	ChainName  = "dinput8_chain.dll"
	MarkerName = "pescoop_dll.ini"
)

type Status struct {
	Installed bool   `json:"installed"`
	Chained   bool   `json:"chained"`
	Message   string `json:"message"`
}

func validate(gameDir string) error {
	if _, err := os.Stat(filepath.Join(gameDir, "pes2013.exe")); err != nil {
		return fmt.Errorf("no pes2013.exe in %s, wrong folder. Fix: pick the folder containing pes2013.exe", gameDir)
	}
	return nil
}

func Check(gameDir string) Status {
	if err := validate(gameDir); err != nil {
		return Status{Message: err.Error()}
	}
	_, markerErr := os.Stat(filepath.Join(gameDir, MarkerName))
	_, chainErr := os.Stat(filepath.Join(gameDir, ChainName))
	st := Status{Installed: markerErr == nil, Chained: chainErr == nil}
	switch {
	case st.Installed && st.Chained:
		st.Message = "DLL installed, existing patch DLL chained"
	case st.Installed:
		st.Message = "DLL installed"
	default:
		st.Message = "DLL not installed. Fix: pescoop dll install --game-dir <folder with pes2013.exe>"
	}
	return st
}

// Install writes proxy as dinput8.dll. Idempotent. Existing
// non-pescoop dinput8.dll moves to dinput8_chain.dll (proxy loads
// it first); marker ini records what we did for exact restore.
func Install(gameDir string, proxy []byte) error {
	if len(proxy) == 0 {
		return fmt.Errorf("proxy DLL is empty. Fix: download a pescoop release that bundles the DLL")
	}
	if err := validate(gameDir); err != nil {
		return err
	}
	proxyPath := filepath.Join(gameDir, ProxyName)
	chainPath := filepath.Join(gameDir, ChainName)
	existing, err := os.ReadFile(proxyPath)
	switch {
	case err == nil && bytes.Equal(existing, proxy):
		// already ours
	case err == nil:
		if _, cerr := os.Stat(chainPath); cerr == nil {
			return fmt.Errorf("%s already exists, refusing to overwrite it. Fix: restore first (pescoop dll restore) or remove it manually", ChainName)
		}
		if err := os.Rename(proxyPath, chainPath); err != nil {
			return fmt.Errorf("chain existing dinput8.dll: %w. Fix: close PES 2013 first, then retry", err)
		}
	case !os.IsNotExist(err):
		return err
	}
	if err := writeAtomic(proxyPath, proxy); err != nil {
		return fmt.Errorf("write proxy DLL: %w. Fix: close PES 2013 first, then retry", err)
	}
	ini := "[pescoop]\nbridge=127.0.0.1:27515\nlog=pescoop_dll.log\n"
	return writeAtomic(filepath.Join(gameDir, MarkerName), []byte(ini))
}

// Restore removes proxy+marker and puts chained DLL back.
func Restore(gameDir string) error {
	if err := validate(gameDir); err != nil {
		return err
	}
	proxyPath := filepath.Join(gameDir, ProxyName)
	chainPath := filepath.Join(gameDir, ChainName)
	if err := os.Remove(proxyPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove proxy DLL: %w. Fix: close PES 2013 first, then retry", err)
	}
	if _, err := os.Stat(chainPath); err == nil {
		if err := os.Rename(chainPath, proxyPath); err != nil {
			return fmt.Errorf("restore chained dinput8.dll: %w", err)
		}
	}
	_ = os.Remove(filepath.Join(gameDir, MarkerName))
	return nil
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".pescoop-tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		// Windows rename cannot replace; destination was moved/ours.
		_ = os.Remove(path)
		return os.Rename(tmp, path)
	}
	return nil
}
