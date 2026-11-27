//go:build !bundled

package main

// Development builds bundle no cloudflared and run the one on PATH.
var (
	bundledCloudflared        []byte
	bundledCloudflaredVersion string
)
