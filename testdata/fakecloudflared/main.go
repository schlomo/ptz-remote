// fakecloudflared stands in for cloudflared in the launcher test: it fails
// right away with a recognizable exit status.
package main

import "os"

func main() { os.Exit(3) }
