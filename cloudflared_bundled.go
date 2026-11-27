//go:build bundled

package main

import (
	_ "embed"
	"strings"
)

// Release builds (scripts/build.sh) carry the official cloudflared for their
// platform, gzipped, at the version pinned in scripts/cloudflared.lock.
var (
	//go:embed bundle/cloudflared.gz
	bundledCloudflared []byte
	//go:embed bundle/cloudflared.version
	bundledCloudflaredVersionLine string
	bundledCloudflaredVersion     = strings.TrimSpace(bundledCloudflaredVersionLine)
)
