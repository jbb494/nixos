// phonecam: the iPhone as a webcam for this machine.
//
// It feeds a v4l2loopback device ("iPhone Cam"). While no app has the device open it shows a placeholder
// frame. When an app (Meet, Zoom, Discord, a browser) opens it, phonecam asks the phone for the camera:
// the phone's web app, if open, starts straight away; otherwise a Web Push notification goes to the phone,
// and tapping it opens the web app, which starts the camera, encodes it to H.264 in hardware (WebCodecs) and
// streams it here on the web app's own WebSocket. phonecam decodes it with ffmpeg and writes the frames into
// the device. When the app closes the device, the phone is told to stop.
//
// Everything goes over one HTTPS connection: the web app is served on 127.0.0.1 and published on the tailnet
// by Tailscale Serve (a real certificate, which the phone needs for the camera, service workers and Web
// Push). Not WebRTC: Safari sends WebRTC's media around VPNs, so it can't reach a tailnet address.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type config struct {
	device     string
	listen     string
	publicURL  string
	width      int
	height     int
	fps        int
	stateDir   string
	allowUsers []string
}

func main() {
	log.SetFlags(0)
	var cfg config
	var allow string
	flag.StringVar(&cfg.device, "device", "/dev/video11", "v4l2loopback device to feed")
	flag.StringVar(&cfg.listen, "listen", "127.0.0.1:18480", "HTTP address for the web app (put Tailscale Serve in front)")
	flag.StringVar(&cfg.publicURL, "public-url", "", "the web app's HTTPS URL as the phone sees it (default: this machine's tailnet name, -https-port)")
	httpsPort := flag.Int("https-port", 8480, "the Tailscale Serve HTTPS port in front of -listen")
	flag.IntVar(&cfg.width, "width", 1920, "output width")
	flag.IntVar(&cfg.height, "height", 1080, "output height")
	flag.IntVar(&cfg.fps, "fps", 30, "output frame rate")
	flag.StringVar(&cfg.stateDir, "state-dir", defaultStateDir(), "where the push keys and subscriptions are kept")
	flag.StringVar(&allow, "allow-user", "owner", `comma-separated Tailscale logins allowed to use the web app ("owner": this machine's owner; "": anyone on the tailnet)`)
	flag.Parse()
	if cfg.publicURL == "" || allow == "owner" {
		ts := tailnetSelf()
		if cfg.publicURL == "" {
			cfg.publicURL = fmt.Sprintf("https://%s:%d", ts.dnsName, *httpsPort)
		}
		if allow == "owner" {
			allow = ts.owner
		}
	}
	cfg.allowUsers = splitList(allow)
	if err := os.MkdirAll(cfg.stateDir, 0o700); err != nil {
		log.Fatal(err)
	}
	if err := run(cfg); err != nil {
		log.Fatal("phonecam: ", err)
	}
}

func defaultStateDir() string {
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "phonecam")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "phonecam")
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

type tailnetInfo struct{ dnsName, owner string }

// tailnetSelf asks the local tailscaled for this machine's tailnet name and its owner's login, waiting while
// Tailscale isn't up yet (right after boot).
func tailnetSelf() tailnetInfo {
	for {
		out, err := exec.Command("tailscale", "status", "--json").Output()
		if err == nil {
			var st struct {
				Self struct {
					DNSName string
					UserID  json.Number
				}
				User map[string]struct{ LoginName string }
			}
			if json.Unmarshal(out, &st) == nil && st.Self.DNSName != "" {
				return tailnetInfo{strings.TrimSuffix(st.Self.DNSName, "."), st.User[st.Self.UserID.String()].LoginName}
			}
		}
		log.Printf("waiting for Tailscale (%v)", err)
		time.Sleep(5 * time.Second)
	}
}
