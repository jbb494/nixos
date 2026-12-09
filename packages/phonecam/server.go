package main

import (
	"embed"
	"errors"
	"encoding/json"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/gorilla/websocket"
)

//go:embed web
var webFiles embed.FS

type server struct {
	cfg  config
	sink *sink
	push *pusher

	mu        sync.Mutex
	clients   map[*client]bool
	sess      *session
	inUse     bool        // some app has the device open right now
	wanted    bool        // ... and has kept it open long enough to count (debounced)
	debounce  *time.Timer //
	pushTimer *time.Timer
}

type client struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *client) send(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	c.conn.WriteJSON(v)
}

func run(cfg config) error {
	push, err := newPusher(cfg.stateDir, cfg.publicURL)
	if err != nil {
		return err
	}
	srv := &server{cfg: cfg, push: push, clients: map[*client]bool{}}
	errc := make(chan error, 3)
	// The web app is up from the start, so the phone can say what's wrong while the device is missing.
	go func() { errc <- http.ListenAndServe(cfg.listen, srv.routes()) }()
	log.Printf("phonecam: web app on %s (%s, for %v)", cfg.listen, cfg.publicURL, cfg.allowUsers)

	waitForDevice(cfg.device)
	sk, err := startSink(cfg)
	if err != nil {
		return err
	}
	srv.mu.Lock()
	srv.sink = sk
	srv.broadcastStateLocked()
	srv.mu.Unlock()
	waiting := placeholder(cfg.width, cfg.height, "iPhone Cam", "Waiting for the phone: tap the notification on your iPhone")
	lost := placeholder(cfg.width, cfg.height, "iPhone Cam", "The phone stopped sending video", "Keep the iPhone Cam app open, with the screen on")
	go func() { errc <- sk.run(waiting, lost) }()
	exclude := map[int]bool{os.Getpid(): true, sk.cmd.Process.Pid: true}
	go func() {
		errc <- watchConsumers(cfg.device, func() map[int]bool { return exclude }, srv.consumersChanged)
	}()
	log.Printf("phonecam: feeding %s at %dx%d", cfg.device, cfg.width, cfg.height)
	return <-errc
}

// consumersChanged debounces the device's users: an app must hold the camera for a moment before the phone
// is asked (apps and PipeWire open every camera briefly just to list it), and the phone is only told to stop
// after the camera has been free for a while (an app switching cameras or restarting its preview).
func (srv *server) consumersChanged(inUse bool) {
	const startAfter, stopAfter = 700 * time.Millisecond, 5 * time.Second
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.inUse = inUse
	if inUse {
		log.Print("device: an app opened the camera")
	} else {
		log.Print("device: no app is using the camera")
	}
	if srv.debounce != nil {
		srv.debounce.Stop()
		srv.debounce = nil
	}
	// Every open counts, also one while the camera is still "wanted" from before (an app that turned its camera
	// off and on within stopAfter): if the phone isn't streaming, it's asked again.
	if !inUse && !srv.wanted {
		return
	}
	delay := stopAfter
	if inUse {
		delay = startAfter
	}
	srv.debounce = time.AfterFunc(delay, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		switch {
		case srv.inUse != inUse:
		case srv.wanted != inUse:
			srv.setWantedLocked(inUse)
		case inUse && srv.sess == nil:
			srv.askPhoneLocked()
		}
	})
}

func (srv *server) setWantedLocked(w bool) {
	srv.wanted = w
	if srv.pushTimer != nil {
		srv.pushTimer.Stop()
		srv.pushTimer = nil
	}
	if w {
		srv.askPhoneLocked()
	} else {
		log.Print("camera no longer wanted: stopping the phone")
		srv.broadcastLocked(map[string]any{"type": "stop"})
		if s := srv.sess; s != nil {
			srv.sess = nil
			srv.sink.setLive(false)
			go s.close()
		}
	}
	srv.broadcastStateLocked()
}

// askPhoneLocked asks for the camera: an open web app starts on the "start" message; if none is open (or it
// doesn't start within a few seconds, e.g. it's in the background), the phone gets a notification.
func (srv *server) askPhoneLocked() {
	log.Print("camera wanted: asking the phone")
	srv.broadcastLocked(map[string]any{"type": "start"})
	if srv.sess != nil {
		return
	}
	if srv.pushTimer != nil {
		srv.pushTimer.Stop()
	}
	wait := 3 * time.Second
	if len(srv.clients) == 0 {
		wait = 0
	}
	srv.pushTimer = time.AfterFunc(wait, func() {
		srv.mu.Lock()
		need := srv.wanted && srv.sess == nil
		srv.mu.Unlock()
		if need {
			srv.notify(false)
		}
	})
}

func (srv *server) notify(force bool) error {
	err := srv.push.send(notice{Title: "Camera needed", Body: "Tap to use your iPhone as the camera.", URL: "/?start=1"}, force)
	if errors.Is(err, errRecentlySent) {
		log.Printf("push: %v", err)
		return nil
	} else if err != nil {
		log.Printf("push: %v", err)
	} else {
		log.Print("push: sent")
	}
	return err
}

func (srv *server) stateLocked() map[string]any {
	return map[string]any{"type": "state", "wanted": srv.wanted, "streaming": srv.sess != nil, "push": srv.push.subscribed(), "device": srv.sink != nil}
}

func (srv *server) broadcastStateLocked() { srv.broadcastLocked(srv.stateLocked()) }

func (srv *server) broadcastLocked(v any) {
	for c := range srv.clients {
		go c.send(v)
	}
}

func (srv *server) endSession(s *session) {
	srv.mu.Lock()
	if srv.sess == s {
		srv.sess = nil
		srv.sink.setLive(false)
		srv.broadcastStateLocked()
		log.Print("phone: stream ended")
	}
	srv.mu.Unlock()
	s.close()
}

func (srv *server) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	files := http.FileServer(http.FS(static))
	// The page and the manifest carry this machine's name: the phone has one home-screen app per computer.
	host := strings.SplitN(strings.TrimPrefix(srv.cfg.publicURL, "https://"), ".", 2)[0]
	named := func(file, ctype string) http.HandlerFunc {
		b, _ := fs.ReadFile(static, file)
		b = []byte(strings.ReplaceAll(string(b), "{{HOST}}", host))
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Type", ctype)
			w.Write(b)
		}
	}
	mux.HandleFunc("GET /{$}", named("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /index.html", named("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /manifest.webmanifest", named("manifest.webmanifest", "application/manifest+json"))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	icons := map[string][]byte{"/icon-192.png": iconPNG(192), "/icon-512.png": iconPNG(512), "/apple-touch-icon.png": iconPNG(180)}
	for path, png := range icons {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Write(png)
		})
	}
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"vapidPublicKey": srv.push.publicKey()})
	})
	mux.HandleFunc("POST /api/subscribe", func(w http.ResponseWriter, r *http.Request) {
		var s webpush.Subscription
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := srv.push.add(s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		srv.mu.Lock()
		srv.broadcastStateLocked()
		srv.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/test-push", func(w http.ResponseWriter, r *http.Request) {
		if err := srv.notify(true); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /ws", srv.ws)
	return srv.allowed(mux)
}

// allowed lets through requests from this machine itself, and over Tailscale Serve only the configured
// tailnet users (Serve names the caller in Tailscale-User-Login).
func (srv *server) allowed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(srv.cfg.allowUsers) > 0 {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			local := r.Header.Get("X-Forwarded-For") == "" && net.ParseIP(host).IsLoopback()
			if !local && !slices.Contains(srv.cfg.allowUsers, r.Header.Get("Tailscale-User-Login")) {
				http.Error(w, "not allowed", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (srv *server) ws(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		o := r.Header.Get("Origin")
		return o == "" || o == strings.TrimSuffix(srv.cfg.publicURL, "/")
	}}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{conn: conn}
	srv.mu.Lock()
	srv.clients[c] = true
	state := srv.stateLocked()
	srv.mu.Unlock()
	c.send(state)
	defer func() {
		srv.mu.Lock()
		delete(srv.clients, c)
		srv.mu.Unlock()
		conn.Close()
	}()
	// Keep the socket alive through Tailscale Serve and notice dead phones.
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error { conn.SetReadDeadline(time.Now().Add(60 * time.Second)); return nil })
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for range t.C {
			c.mu.Lock()
			err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	// Text messages are JSON control messages; binary ones are the video of a running stream.
	conn.SetReadLimit(8 << 20)
	defer func() {
		srv.mu.Lock()
		s := srv.sess
		srv.mu.Unlock()
		if s != nil && s.c == c {
			srv.endSession(s)
		}
	}()
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		if kind == websocket.BinaryMessage {
			srv.mu.Lock()
			s := srv.sess
			srv.mu.Unlock()
			if s != nil && s.c == c {
				s.write(data)
			}
			continue
		}
		var msg struct {
			Type   string `json:"type"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Codec  string `json:"codec"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "stream":
			srv.mu.Lock()
			if srv.sink == nil {
				srv.mu.Unlock()
				c.send(map[string]any{"type": "error", "message": "the camera device isn't ready on the computer (" + srv.cfg.device + ")"})
				continue
			}
			s, err := srv.newSession(c)
			if err != nil {
				srv.mu.Unlock()
				log.Printf("decoder: %v", err)
				c.send(map[string]any{"type": "error", "message": err.Error()})
				continue
			}
			old := srv.sess
			srv.sess = s
			srv.sink.setLive(true)
			if srv.pushTimer != nil {
				srv.pushTimer.Stop()
				srv.pushTimer = nil
			}
			srv.broadcastStateLocked()
			srv.mu.Unlock()
			if old != nil {
				if old.c != c {
					go old.c.send(map[string]any{"type": "stop"})
				}
				old.close()
			}
			log.Printf("phone: streaming %dx%d %s", msg.Width, msg.Height, msg.Codec)
		case "stop":
			srv.mu.Lock()
			s := srv.sess
			srv.mu.Unlock()
			if s != nil && s.c == c {
				srv.endSession(s)
			}
		}
	}
}
