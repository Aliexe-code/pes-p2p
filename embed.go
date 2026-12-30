// Package pescoop embeds the VERSION file so dev builds report the
// real version; release builds override via -ldflags.
package pescoop

import (
	_ "embed"
	"encoding/base64"
)

//go:embed VERSION
var VersionFile string

// ProxyDLL is the prebuilt 32-bit dinput8 proxy (dll/, ADR-0003),
// embedded so install needs no separate download.
//
//go:embed dll/dist/dinput8.dll.b64
var proxyDLLB64 string

// ProxyDLL is the decoded proxy bytes.
var ProxyDLL = mustB64(proxyDLLB64)

func mustB64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic("pescoop: embedded DLL corrupt: " + err.Error())
	}
	return b
}
