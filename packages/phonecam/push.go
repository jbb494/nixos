package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// pusher sends Web Push notifications to the phone's installed web app. The VAPID key pair is made once and
// kept in the state dir (a new key would invalidate every subscription); subscriptions are kept there too.
type pusher struct {
	subject string
	dir     string

	mu       sync.Mutex
	pub      string
	priv     string
	subs     []webpush.Subscription
	lastSent time.Time
}

func newPusher(dir, subject string) (*pusher, error) {
	p := &pusher{subject: subject, dir: dir}
	keys := struct{ Public, Private string }{}
	kf := filepath.Join(dir, "vapid.json")
	if b, err := os.ReadFile(kf); err == nil {
		if err := json.Unmarshal(b, &keys); err != nil {
			return nil, fmt.Errorf("%s: %w", kf, err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		priv, pub, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		keys.Public, keys.Private = pub, priv
		if err := writeJSON(kf, keys); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	p.pub, p.priv = keys.Public, keys.Private
	if b, err := os.ReadFile(filepath.Join(dir, "subscriptions.json")); err == nil {
		json.Unmarshal(b, &p.subs)
	}
	return p, nil
}

func (p *pusher) publicKey() string { return p.pub }

func (p *pusher) subscribed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.subs) > 0
}

func (p *pusher) add(s webpush.Subscription) error {
	if s.Endpoint == "" || s.Keys.P256dh == "" || s.Keys.Auth == "" {
		return errors.New("incomplete subscription")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, old := range p.subs {
		if old.Endpoint == s.Endpoint {
			p.subs[i] = s
			return p.saveLocked()
		}
	}
	p.subs = append(p.subs, s)
	log.Printf("push: new subscription (%d in total)", len(p.subs))
	return p.saveLocked()
}

func (p *pusher) saveLocked() error {
	return writeJSON(filepath.Join(p.dir, "subscriptions.json"), p.subs)
}

var errRecentlySent = errors.New("skipped, one was sent less than 10 s ago")

type notice struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// send notifies every subscribed device. Unless forced, it sends at most one notification per
// minInterval (test notifications aside), so an app that keeps reopening the camera can't flood the phone.
func (p *pusher) send(n notice, force bool) error {
	const minInterval = 10 * time.Second
	p.mu.Lock()
	if !force {
		if time.Since(p.lastSent) < minInterval {
			p.mu.Unlock()
			return errRecentlySent
		}
		p.lastSent = time.Now() // test notifications (forced) don't hold back the real ones
	}
	subs := append([]webpush.Subscription(nil), p.subs...)
	p.mu.Unlock()
	if len(subs) == 0 {
		return errors.New("no phone has enabled notifications yet")
	}
	payload, _ := json.Marshal(n)
	var gone []string
	var errs []error
	for _, s := range subs {
		resp, err := webpush.SendNotification(payload, &s, &webpush.Options{
			Subscriber:      p.subject,
			VAPIDPublicKey:  p.pub,
			VAPIDPrivateKey: p.priv,
			TTL:             60, // a camera request is useless a minute later
			Urgency:         webpush.UrgencyHigh,
			Topic:           "camera",
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		switch {
		case resp.StatusCode == 404 || resp.StatusCode == 410:
			gone = append(gone, s.Endpoint)
		case resp.StatusCode >= 300:
			errs = append(errs, fmt.Errorf("push service: %s %s", resp.Status, body))
		}
	}
	if len(gone) > 0 {
		p.mu.Lock()
		kept := p.subs[:0]
		for _, s := range p.subs {
			drop := false
			for _, g := range gone {
				drop = drop || s.Endpoint == g
			}
			if !drop {
				kept = append(kept, s)
			}
		}
		p.subs = kept
		p.saveLocked()
		p.mu.Unlock()
		log.Printf("push: dropped %d expired subscription(s)", len(gone))
	}
	return errors.Join(errs...)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
