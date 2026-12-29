// House Jam: a shared Spotify queue for Sonos. Standard library only.
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"math"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var page []byte

const redirectURI = "http://127.0.0.1:8899/callback"

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

var (
	pin       = env("ADMIN_PIN", "")
	subnet    = env("SONOS_SUBNET", "192.168.1.0/24")
	publicURL = env("PUBLIC_URL", "")
	dataDir   = env("DATA_DIR", "/data")
	listen    = env("LISTEN", ":8899")
	hc        = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, Proxy: http.ProxyFromEnvironment}}
	spotifyRe = regexp.MustCompile("<Service Id=\"([0-9]+)\" Name=\"Spotify\"")
	idRe      = regexp.MustCompile("^[A-Za-z0-9]{22}\\z")
)

// ---------- settings on disk ----------

type config struct {
	Secret, ClientID, Refresh, Speaker, Look, Color string
	Closed                                          bool // Jam closed to guests
}

var (
	cfgMu sync.Mutex
	cfg   config
)

func loadCfg() {
	if b, err := os.ReadFile(filepath.Join(dataDir, "config.json")); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			log.Fatal("invalid config.json: ", err)
		}
	}
	if cfg.Secret == "" {
		b := make([]byte, 32)
		rand.Read(b)
		setCfg(func(c *config) { c.Secret = hex.EncodeToString(b) })
	}
}

func getCfg() config { cfgMu.Lock(); defer cfgMu.Unlock(); return cfg }

func setCfg(f func(*config)) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	f(&cfg)
	b, _ := json.Marshal(cfg)
	p := filepath.Join(dataDir, "config.json")
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		log.Print("saving: ", err)
		return
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		log.Print("saving: ", err)
	}
}

// lookName: the look chosen by the admin, "vinile" (Vinyl) by default.
func lookName() string {
	if getCfg().Look == "classico" {
		return "classico"
	}
	return "vinile"
}

// "Vinyl" colours (same as index.html): background, accent, text, grooves, page
type rgb [3]float64

type tint struct{ base, acc, ink, groove, bg rgb }

const firstColor = "petrolio"

var tints = map[string]tint{
	"prugna":   {rgb{75, 18, 56}, rgb{255, 138, 107}, rgb{38, 6, 25}, rgb{71, 32, 58}, rgb{251, 244, 245}},
	"petrolio": {rgb{10, 74, 82}, rgb{255, 178, 107}, rgb{6, 38, 43}, rgb{29, 68, 74}, rgb{242, 247, 246}},
	"ciliegia": {rgb{189, 17, 64}, rgb{255, 208, 218}, rgb{46, 6, 17}, rgb{84, 32, 47}, rgb{255, 245, 246}},
	"nero":     {rgb{26, 26, 28}, rgb{255, 122, 51}, rgb{12, 12, 13}, rgb{44, 44, 47}, rgb{246, 245, 243}},
	"blu":      {rgb{42, 46, 255}, rgb{232, 255, 71}, rgb{11, 13, 46}, rgb{28, 31, 77}, rgb{242, 243, 255}},
}

func hexOf(c rgb) string { return fmt.Sprintf("#%02x%02x%02x", int(c[0]), int(c[1]), int(c[2])) }

func colorName() string {
	if c := getCfg().Color; tints[c] != (tint{}) {
		return c
	}
	return firstColor
}

// icon draws the app icon (a record with its progress ring) without external files.
func icon(w io.Writer, n int) error {
	k := tints[colorName()]
	blu, ink, cit := k.base, k.ink, k.acc
	m := image.NewRGBA(image.Rect(0, 0, n, n))
	h := float64(n) / 2
	for y := range n {
		for x := range n {
			dx, dy := (float64(x)+.5-h)/h, (float64(y)+.5-h)/h
			r := math.Hypot(dx, dy)
			c := blu
			// in: how much of the point is inside the circle of radius q, blended over one pixel
			in := func(q float64) float64 { return max(0, min(1, (q-r)*h+.5)) }
			mix := func(to rgb, a float64) {
				for i := range c {
					c[i] += (to[i] - c[i]) * a
				}
			}
			ring := in(.76) - in(.68)
			mix(rgb{255, 255, 255}, ring*.22)
			if a := math.Atan2(dx, -dy); a >= 0 || a < -1.9 {
				mix(cit, ring)
			}
			mix(ink, in(.61))
			mix(k.groove, (in(.5)-in(.485))+(in(.42)-in(.405)))
			mix(cit, in(.27))
			mix(ink, in(.06))
			m.SetRGBA(x, y, color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255})
		}
	}
	return png.Encode(w, m)
}

func manifest(ita bool) map[string]any {
	col := colorName()
	bg, th := hexOf(tints[col].bg), hexOf(tints[col].base)
	if lookName() == "classico" {
		bg, th = "#121212", "#121212"
	}
	var ic []map[string]string
	for _, s := range []string{"192", "512"} {
		for _, p := range []string{"any", "maskable"} {
			ic = append(ic, map[string]string{"src": "/icon-" + s + ".png?" + col, "sizes": s + "x" + s, "type": "image/png", "purpose": p})
		}
	}
	lang, name, desc := "en", "House Jam", "The shared queue at home: pick the next song."
	if ita {
		lang, name, desc = "it", "Jam di casa", "La coda di casa: scegli la prossima canzone."
	}
	return map[string]any{"id": "/", "name": name, "short_name": "Jam", "description": desc,
		"lang": lang, "start_url": "/", "scope": "/", "display": "standalone", "orientation": "any",
		"background_color": bg, "theme_color": th, "icons": ic}
}

// ---------- Sonos ----------

type speaker struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IP    string `json:"-"`
	Coord string `json:"-"`
}

var (
	spMu     sync.Mutex
	speakers []speaker
	spAt     time.Time
)

func soap(ip, path, svc, act string, kv ...string) (string, error) {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?><s:Envelope xmlns:s=\"http://schemas.xmlsoap.org/soap/envelope/\" s:encodingStyle=\"http://schemas.xmlsoap.org/soap/encoding/\"><s:Body><u:" + act + " xmlns:u=\"urn:schemas-upnp-org:service:" + svc + ":1\">")
	for i := 0; i+1 < len(kv); i += 2 {
		b.WriteString("<" + kv[i] + ">" + html.EscapeString(kv[i+1]) + "</" + kv[i] + ">")
	}
	b.WriteString("</u:" + act + "></s:Body></s:Envelope>")
	req, err := http.NewRequest("POST", "http://"+ip+":1400"+path, strings.NewReader(b.String()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/xml; charset=\"utf-8\"")
	req.Header.Set("SOAPACTION", "\"urn:schemas-upnp-org:service:"+svc+":1#"+act+"\"")
	r, err := hc.Do(req)
	if err != nil {
		return "", errors.New("the Sonos is not answering")
	}
	defer r.Body.Close()
	out, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return "", err
	}
	if r.StatusCode != 200 {
		return "", fmt.Errorf("Sonos: error %s (%s)", field(string(out), "errorCode"), act)
	}
	return string(out), nil
}

func field(s, name string) string {
	i := strings.Index(s, "<"+name+">")
	if i < 0 {
		return ""
	}
	s = s[i+len(name)+2:]
	j := strings.Index(s, "</"+name+">")
	if j < 0 {
		return ""
	}
	return html.UnescapeString(s[:j])
}

func avt(ip, act string, kv ...string) (string, error) {
	return soap(ip, "/MediaRenderer/AVTransport/Control", "AVTransport", act, append([]string{"InstanceID", "0"}, kv...)...)
}

func topology(ip string) ([]speaker, error) {
	r, err := soap(ip, "/ZoneGroupTopology/Control", "ZoneGroupTopology", "GetZoneGroupState")
	if err != nil {
		return nil, err
	}
	var z struct {
		G []struct {
			C string `xml:"Coordinator,attr"`
			M []struct {
				U string `xml:"UUID,attr"`
				L string `xml:"Location,attr"`
				N string `xml:"ZoneName,attr"`
				I string `xml:"Invisible,attr"`
			} `xml:"ZoneGroupMember"`
		} `xml:"ZoneGroups>ZoneGroup"`
	}
	if err := xml.Unmarshal([]byte(field(r, "ZoneGroupState")), &z); err != nil {
		return nil, err
	}
	var all []speaker
	ips := map[string]string{}
	for _, g := range z.G {
		for _, m := range g.M {
			u, err := url.Parse(m.L)
			if err != nil {
				continue
			}
			ips[m.U] = u.Hostname()
			if m.I != "1" {
				all = append(all, speaker{m.U, m.N, u.Hostname(), g.C})
			}
		}
	}
	for i := range all {
		all[i].Coord = ips[all[i].Coord]
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

func scan() []speaker {
	p, err := netip.ParsePrefix(subnet)
	if err != nil || p.Bits() < 22 {
		log.Print("invalid SONOS_SUBNET (use for example 192.168.1.0/24, /22 at most)")
		return nil
	}
	found := make(chan string, 1024)
	sem := make(chan struct{}, 48)
	var wg sync.WaitGroup
	for a := p.Masked().Addr(); p.Contains(a); a = a.Next() {
		ip := a.String()
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			if c, err := net.DialTimeout("tcp", ip+":1400", 900*time.Millisecond); err == nil {
				c.Close()
				found <- ip
			}
		}()
	}
	wg.Wait()
	close(found)
	for ip := range found {
		if s, err := topology(ip); err == nil && len(s) > 0 {
			return s
		}
	}
	return nil
}

func getSpeakers(force bool) []speaker {
	spMu.Lock()
	defer spMu.Unlock()
	if !force && len(speakers) > 0 && time.Since(spAt) < 30*time.Second {
		return speakers
	}
	if !force {
		for _, s := range speakers {
			if n, err := topology(s.IP); err == nil && len(n) > 0 {
				speakers, spAt = n, time.Now()
				return speakers
			}
		}
		if time.Since(spAt) < 15*time.Second {
			return speakers
		}
	}
	if n := scan(); len(n) > 0 {
		speakers = n
	}
	spAt = time.Now()
	return speakers
}

func current() (speaker, error) {
	id := getCfg().Speaker
	if id == "" {
		return speaker{}, errors.New("the admin has not chosen a Sonos yet")
	}
	for _, s := range getSpeakers(false) {
		if s.ID == id && s.Coord != "" {
			return s, nil
		}
	}
	return speaker{}, errors.New("Sonos not found on the network")
}

var (
	svcMu sync.Mutex
	svc   string
)

// svcType is the number Sonos gives to Spotify: it changes from country to country, so the
// speaker is asked once. Sonos then fills in the linked account by itself.
func svcType() string {
	svcMu.Lock()
	defer svcMu.Unlock()
	if svc != "" {
		return svc
	}
	if sp, err := current(); err == nil {
		r, err := soap(sp.IP, "/MusicServices/Control", "MusicServices", "ListAvailableServices")
		if m := spotifyRe.FindStringSubmatch(field(r, "AvailableServiceDescriptorList")); err == nil && m != nil {
			n, _ := strconv.Atoi(m[1])
			svc = strconv.Itoa(n*256 + 7)
			return svc
		}
	}
	return "3079"
}

func trackURI(id string) string {
	return "x-sonos-spotify:spotify%3atrack%3a" + id
}

func didl(id, class string) string {
	return "<DIDL-Lite xmlns:dc=\"http://purl.org/dc/elements/1.1/\" xmlns:upnp=\"urn:schemas-upnp-org:metadata-1-0/upnp/\" xmlns:r=\"urn:schemas-rinconnetworks-com:metadata-1-0/\" xmlns=\"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/\"><item id=\"" + id + "\" parentID=\"-1\" restricted=\"true\"><dc:title>Spotify</dc:title><upnp:class>" + class + "</upnp:class><desc id=\"cdudn\" nameSpace=\"urn:schemas-rinconnetworks-com:metadata-1-0/\">SA_RINCON" + svcType() + "_X_#Svc" + svcType() + "-0-Token</desc></item></DIDL-Lite>"
}

func trackMeta(id string) string {
	return didl("00032020spotify%3atrack%3a"+id, "object.item.audioItem.musicTrack")
}

func enqueue(ip, uri, meta string, pos int) (int, error) {
	r, err := avt(ip, "AddURIToQueue", "EnqueuedURI", uri, "EnqueuedURIMetaData", meta, "DesiredFirstTrackNumberEnqueued", strconv.Itoa(pos), "EnqueueAsNext", "0")
	if err != nil {
		return 0, err
	}
	n, _ := strconv.Atoi(field(r, "FirstTrackNumberEnqueued"))
	return n, nil
}

const batch = 8 // Sonos takes ~0.2 s per song: small blocks, so nobody has to wait

// enqueueStart queues the first block at once; the rest follows in the background, letting
// commands and requests through between blocks. Call it with jamMu held.
func enqueueStart(ip string, ids []string) error {
	n := min(batch, len(ids))
	if err := enqueueMany(ip, ids[:n], 0); err != nil {
		return err
	}
	g := fillGen
	go func() {
		for rest := ids[n:]; len(rest) > 0; {
			time.Sleep(300 * time.Millisecond)
			k := min(batch, len(rest))
			jamMu.Lock()
			if g != fillGen {
				jamMu.Unlock()
				return
			}
			if sp, err := current(); err == nil {
				ip = sp.Coord
			}
			err := enqueueMany(ip, rest[:k], 0)
			refresh(true)
			jamMu.Unlock()
			if err != nil {
				log.Print("loading the queue: ", err)
				return
			}
			rest = rest[k:]
		}
	}()
	return nil
}

func enqueueMany(ip string, ids []string, pos int) error {
	for i := 0; i < len(ids); i += batch {
		part := ids[i:min(i+batch, len(ids))]
		var u, m []string
		for _, id := range part {
			u = append(u, trackURI(id))
			m = append(m, trackMeta(id))
		}
		p := 0
		if pos > 0 {
			p = pos + i
		}
		if _, err := avt(ip, "AddMultipleURIsToQueue", "UpdateID", "0", "NumberOfURIs", strconv.Itoa(len(part)), "EnqueuedURIs", strings.Join(u, " "), "EnqueuedURIsMetaData", strings.Join(m, " "), "ContainerURI", "", "ContainerMetaData", "", "DesiredFirstTrackNumberEnqueued", strconv.Itoa(p), "EnqueueAsNext", "0"); err != nil {
			return err
		}
	}
	return nil
}

type item struct {
	N      int    `json:"n,omitempty"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Art    string `json:"art"`
	By     string `json:"by,omitempty"`
}

type didlItem struct {
	Res    string `xml:"res"`
	Title  string `xml:"title"`
	Artist string `xml:"creator"`
	Art    string `xml:"albumArtURI"`
}

func parseDIDL(s, ip string) []item {
	var d struct {
		I []didlItem `xml:"item"`
	}
	if xml.Unmarshal([]byte(s), &d) != nil {
		return nil
	}
	out := make([]item, 0, len(d.I))
	for _, x := range d.I {
		art := x.Art
		if strings.HasPrefix(art, "/") {
			art = "http://" + ip + ":1400" + art
		}
		out = append(out, item{ID: trackID(x.Res), Title: x.Title, Artist: x.Artist, Art: art})
	}
	return out
}

func trackID(uri string) string {
	_, s, ok := strings.Cut(strings.ReplaceAll(strings.ToLower(uri[:min(len(uri), 40)]), "%3a", ":"), "spotify:track:")
	if !ok || len(s) == 0 {
		return ""
	}
	// the ID is case-sensitive: take it from the original
	i := strings.Index(strings.ToLower(uri), "track%3a")
	k := 8
	if i < 0 {
		i, k = strings.Index(strings.ToLower(uri), "track:"), 6
	}
	if i < 0 || len(uri) < i+k+22 {
		return ""
	}
	if id := uri[i+k : i+k+22]; idRe.MatchString(id) {
		return id
	}
	return ""
}

func browse(ip string, start, count int) ([]item, int, error) {
	r, err := soap(ip, "/MediaServer/ContentDirectory/Control", "ContentDirectory", "Browse", "ObjectID", "Q:0", "BrowseFlag", "BrowseDirectChildren", "Filter", "dc:title,res,dc:creator,upnp:albumArtURI", "StartingIndex", strconv.Itoa(start), "RequestedCount", strconv.Itoa(count), "SortCriteria", "")
	if err != nil {
		return nil, 0, err
	}
	total, _ := strconv.Atoi(field(r, "TotalMatches"))
	q := parseDIDL(field(r, "Result"), ip)
	for i := range q {
		q[i].N = start + i + 1
	}
	return q, total, nil
}

// ---------- shared state ----------

type state struct {
	Speaker string `json:"speaker"`
	SpID    string `json:"speakerId"`
	Error   string `json:"error,omitempty"`
	Note    string `json:"note,omitempty"`
	Spotify bool   `json:"spotify"`
	Status  string `json:"status"`
	Now     *item  `json:"now"`
	Pos     int    `json:"pos"`
	Dur     int    `json:"dur"`
	Queue   []item `json:"queue"`
	Total   int    `json:"total"`
	Queued  int    `json:"queued"` // how many songs in Queue are requests
	From    string `json:"from"`   // name of the playlist in the background
	Volume  int    `json:"volume"`
	track   int
	fromQ   bool
}

type wish struct {
	id, by string
	played bool
}

var (
	pubMu   sync.Mutex
	pub     state      // copy for readers while the queue is busy
	jamMu   sync.Mutex // serialises queue reads and changes
	last    state
	lastAt  time.Time
	queAt   time.Time
	wishes  []wish
	playing string // name of the playlist started by the admin
	active  bool   // our queue is playing: watch it even with no phones connected
	goodAt  int    // last song actually heard, and at which second
	goodPo  int
	saves   []time.Time
	fillGen int       // changes when a background load is no longer needed
	cutAt   time.Time // last unwanted interruption
)

func secs(s string) int {
	t := 0
	for _, p := range strings.Split(s, ":") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0
		}
		t = t*60 + n
	}
	return t
}

// markQueued tells the queue (requests, right after the current song) from the
// playlist music: it stops at the first song nobody asked for.
func markQueued(q []item) int {
	used := make([]bool, len(wishes))
	for i := range q {
		k := slices.IndexFunc(wishes, func(w wish) bool { return w.id == q[i].ID && !w.played })
		for k >= 0 && used[k] {
			j := slices.IndexFunc(wishes[k+1:], func(w wish) bool { return w.id == q[i].ID && !w.played })
			if j < 0 {
				k = -1
				break
			}
			k += 1 + j
		}
		if k < 0 {
			return i
		}
		used[k] = true
		q[i].By = wishes[k].by
	}
	return len(q)
}

func byOf(id string) string {
	for _, w := range wishes {
		if w.id == id {
			return w.by
		}
	}
	return ""
}

// refresh must be called with jamMu held; many phones = one read every 2 s.
func refresh(force bool) state {
	if !force && time.Since(lastAt) < 2*time.Second {
		return last
	}
	old := last
	s := state{Queue: []item{}}
	defer func() {
		last, lastAt = s, time.Now()
		pubMu.Lock()
		pub = s
		pubMu.Unlock()
	}()
	sp, err := current()
	if err != nil {
		s.Error = err.Error()
		return s
	}
	s.Speaker, s.SpID = sp.Name, sp.ID
	ip := sp.Coord
	ti, err := avt(ip, "GetTransportInfo")
	if err != nil {
		s.Error = err.Error()
		return s
	}
	s.Status = field(ti, "CurrentTransportState")
	pi, err := avt(ip, "GetPositionInfo")
	if err != nil {
		s.Error = err.Error()
		return s
	}
	s.track, _ = strconv.Atoi(field(pi, "Track"))
	s.Pos, s.Dur = secs(field(pi, "RelTime")), secs(field(pi, "TrackDuration"))
	if mi, err := avt(ip, "GetMediaInfo"); err == nil {
		s.fromQ = strings.HasPrefix(field(mi, "CurrentURI"), "x-rincon-queue:")
	}
	if now := parseDIDL(field(pi, "TrackMetaData"), ip); len(now) > 0 {
		s.Now = &now[0]
		if id := trackID(field(pi, "TrackURI")); id != "" {
			s.Now.ID = id
		}
	}
	if v, err := soap(sp.IP, "/MediaRenderer/RenderingControl/Control", "RenderingControl", "GetVolume", "InstanceID", "0", "Channel", "Master"); err == nil {
		s.Volume, _ = strconv.Atoi(field(v, "CurrentVolume"))
	}
	nowID := ""
	if s.Now != nil {
		nowID = s.Now.ID
	}
	keep := wishes[:0]
	for _, w := range wishes {
		if w.id == nowID && s.Status != "STOPPED" {
			w.played = true
		} else if w.played {
			continue
		}
		keep = append(keep, w)
	}
	wishes = keep
	if !force && old.SpID == s.SpID && old.track == s.track && old.fromQ == s.fromQ && old.Error == "" && time.Since(queAt) < 10*time.Second {
		s.Queue, s.Total = slices.Clone(old.Queue), old.Total
	} else {
		start := 0
		if s.fromQ {
			start = s.track
		}
		q, total, err := browse(ip, start, 60)
		if err == nil {
			s.Total = max(0, total-start)
			if q != nil {
				s.Queue = q
			}
		}
		queAt = time.Now()
	}
	if s.Now != nil {
		s.Now.By = byOf(s.Now.ID)
	}
	for i := range s.Queue {
		s.Queue[i].By = ""
	}
	if s.fromQ {
		s.Queued = markQueued(s.Queue)
	}
	s.From = playing
	if time.Since(cutAt) < 3*time.Minute {
		s.Note = "The music stopped by itself. This usually happens when the same Spotify account is also playing on another device: pause it there."
	}
	if !s.fromQ || s.Status == "PAUSED_PLAYBACK" {
		active = false
	} else if s.Status == "PLAYING" && s.Pos >= 2 {
		active, goodAt, goodPo = true, s.track, s.Pos
	} else if s.Status == "STOPPED" && active {
		active = false
		if goodAt > 0 && rescue(sp, s.track+s.Total) {
			s = refresh(true)
		}
	}
	return s
}

// rescue: sometimes Sonos skips the whole queue in a moment and stops on the first song.
// If songs were left it restarts from where it was, at most 3 times in 5 minutes.
func rescue(sp speaker, total int) bool {
	pos := goodAt
	if goodPo > 45 {
		pos++
	}
	for len(saves) > 0 && time.Since(saves[0]) > 5*time.Minute {
		saves = saves[1:]
	}
	if goodAt >= total || pos > total {
		return false
	}
	cutAt = time.Now()
	if len(saves) >= 3 {
		return false
	}
	saves = append(saves, time.Now())
	log.Printf("queue interrupted at song %d of %d: restarting", pos, total)
	return playQueue(sp, coordID(sp), pos) == nil
}

func watch() {
	for {
		time.Sleep(4 * time.Second)
		jamMu.Lock()
		if active {
			refresh(false)
		}
		jamMu.Unlock()
	}
}

func playQueue(sp speaker, coordID string, pos int) error {
	active, goodAt, goodPo = true, pos, 0
	if _, err := avt(sp.Coord, "SetAVTransportURI", "CurrentURI", "x-rincon-queue:"+coordID+"#0", "CurrentURIMetaData", ""); err != nil {
		return err
	}
	avt(sp.Coord, "SetPlayMode", "NewPlayMode", "NORMAL")
	if pos > 1 {
		if _, err := avt(sp.Coord, "Seek", "Unit", "TRACK_NR", "Target", strconv.Itoa(pos)); err != nil {
			return err
		}
	}
	if _, err := avt(sp.Coord, "Play", "Speed", "1"); err != nil {
		return err
	}
	// from cold, Sonos reports STOPPED for a few seconds: wait until it really starts,
	// otherwise a guest's request would seem to arrive with the music stopped
	for range 25 {
		r, err := avt(sp.Coord, "GetTransportInfo")
		if err == nil && field(r, "CurrentTransportState") == "PLAYING" {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	return errors.New("the Sonos did not start: check that Spotify is linked in the Sonos app")
}

// moveMusic moves queue and playback to another speaker: the new one joins the old
// one's group, which then hands over control and leaves.
func moveMusic(old, to speaker) bool {
	if old.Coord != old.IP || to.Coord != to.IP {
		return false
	}
	ti, err := avt(old.IP, "GetTransportInfo")
	was := field(ti, "CurrentTransportState")
	if err != nil || was != "PLAYING" && was != "PAUSED_PLAYBACK" {
		return false
	}
	if _, err := avt(to.IP, "SetAVTransportURI", "CurrentURI", "x-rincon:"+old.ID, "CurrentURIMetaData", ""); err != nil {
		return false
	}
	time.Sleep(1500 * time.Millisecond)
	_, err = avt(old.IP, "DelegateGroupCoordinationTo", "NewCoordinator", to.ID, "RejoinGroup", "0")
	if err != nil { // better two separate speakers than half a group
		log.Print("moving the music: ", err)
		avt(to.IP, "BecomeCoordinatorOfStandaloneGroup")
	}
	time.Sleep(time.Second)
	if err == nil { // the old speaker is alone again: it must go quiet
		avt(old.IP, "Stop")
	}
	spMu.Lock()
	speakers, spAt = slices.Clone(speakers), time.Time{}
	spMu.Unlock()
	return err == nil
}

func coordID(sp speaker) string {
	for _, s := range getSpeakers(false) {
		if s.IP == sp.Coord {
			return s.ID
		}
	}
	return sp.ID
}

// slot says where to insert: right after the current song (next) or after all the
// requests already queued, but always before the playlist. 0 = at the very end.
func slot(s state, ip string, next bool) (int, []item, error) {
	if !s.fromQ || s.Status == "STOPPED" || s.Status == "" {
		return 0, nil, nil
	}
	q, _, err := browse(ip, s.track, len(wishes)+1)
	if err != nil {
		return 0, nil, err
	}
	q = q[:markQueued(q)]
	if next {
		return s.track + 1, q, nil
	}
	return s.track + 1 + len(q), q, nil
}

func addWish(id, by string, next bool) (string, error) {
	jamMu.Lock()
	defer jamMu.Unlock()
	s := refresh(true)
	if s.Error != "" {
		return "", errors.New(s.Error)
	}
	sp, err := current()
	if err != nil {
		return "", err
	}
	if s.Now != nil && s.Now.ID == id && s.Status == "PLAYING" {
		return "", errors.New("we are listening to it right now!")
	}
	pos, queued, err := slot(s, sp.Coord, next)
	if err != nil {
		return "", err
	}
	for _, q := range queued {
		if q.ID == id {
			return "", errors.New("this song is already in the queue")
		}
	}
	at, err := enqueue(sp.Coord, trackURI(id), trackMeta(id), pos)
	if err != nil {
		return "", err
	}
	wishes = append(wishes, wish{id: id, by: by})
	msg := "Plays after this one"
	if !next && len(queued) > 0 {
		msg = fmt.Sprintf("At the end of the queue: it is number %d", len(queued)+1)
	}
	if s.Status == "STOPPED" || s.Status == "" {
		if err := playQueue(sp, coordID(sp), at); err != nil {
			return "", err
		}
		msg = "Here we go!"
	}
	refresh(true)
	return msg, nil
}

// ---------- Spotify ----------

var (
	tokMu    sync.Mutex
	token    string
	tokExp   time.Time
	verifier string
	oaState  string
	errAuth  = errors.New("the admin needs to reconnect Spotify")
)

func randStr() string {
	b := make([]byte, 48)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenCall(v url.Values) error { // with tokMu held
	r, err := hc.PostForm("https://accounts.spotify.com/api/token", v)
	if err != nil {
		return errors.New("Spotify cannot be reached")
	}
	defer r.Body.Close()
	var t struct {
		A string `json:"access_token"`
		R string `json:"refresh_token"`
		E int    `json:"expires_in"`
		X string `json:"error"`
		D string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&t)
	if t.A == "" {
		if t.X == "invalid_grant" && v.Get("grant_type") == "refresh_token" {
			setCfg(func(c *config) { c.Refresh = "" })
			return errAuth
		}
		return errors.New("Spotify: " + t.X + " " + t.D)
	}
	token, tokExp = t.A, time.Now().Add(time.Duration(t.E-60)*time.Second)
	if t.R != "" {
		setCfg(func(c *config) { c.Refresh = t.R })
	}
	return nil
}

func getToken() (string, error) {
	tokMu.Lock()
	defer tokMu.Unlock()
	if token != "" && time.Now().Before(tokExp) {
		return token, nil
	}
	c := getCfg()
	if c.Refresh == "" {
		return "", errAuth
	}
	err := tokenCall(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.Refresh}, "client_id": {c.ClientID}})
	return token, err
}

func spotify(path string, out any) error {
	t, err := getToken()
	if err != nil {
		return err
	}
	req, _ := http.NewRequest("GET", "https://api.spotify.com/v1"+path, nil)
	req.Header.Set("Authorization", "Bearer "+t)
	r, err := hc.Do(req)
	if err != nil {
		return errors.New("Spotify cannot be reached")
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == 429:
		return errors.New("Spotify asks for a break: try again in " + r.Header.Get("Retry-After") + " seconds")
	case r.StatusCode == 401:
		tokMu.Lock()
		token = ""
		tokMu.Unlock()
		return errAuth
	case r.StatusCode != 200:
		return fmt.Errorf("Spotify: error %d", r.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(out)
}

type images []struct {
	URL string `json:"url"`
}

func (i images) pick() string { // the second to last is the medium one
	if len(i) == 0 {
		return ""
	}
	return i[max(0, len(i)-2)].URL
}

type spTrack struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Images images `json:"images"`
	} `json:"album"`
	Images images `json:"images"`
	Owner  struct {
		Name string `json:"display_name"`
	} `json:"owner"`
}

func (t spTrack) item() item {
	var a []string
	for _, x := range t.Artists {
		a = append(a, x.Name)
	}
	if len(a) == 0 && t.Owner.Name != "" {
		a = []string{t.Owner.Name}
	}
	art := t.Album.Images.pick()
	if art == "" {
		art = t.Images.pick()
	}
	return item{ID: t.ID, Title: t.Name, Artist: strings.Join(a, ", "), Art: art}
}

type spPage struct {
	Items []*spTrack `json:"items"`
	Next  string     `json:"next"`
}

func (p spPage) list() []item {
	out := []item{}
	for _, t := range p.Items { // search results may contain null
		if t != nil && idRe.MatchString(t.ID) {
			out = append(out, t.item())
		}
	}
	return out
}

type results struct {
	Tracks    []item `json:"tracks"`
	Albums    []item `json:"albums,omitempty"`
	Playlists []item `json:"playlists,omitempty"`
	Link      bool   `json:"link,omitempty"`
}

var (
	seaMu sync.Mutex
	seaC  = map[string]results{}
)

func search(q string, all bool) (results, error) {
	types := "track"
	if all {
		types = "track,album,playlist"
	}
	key := types + "|" + strings.ToLower(q)
	seaMu.Lock()
	c, ok := seaC[key]
	seaMu.Unlock()
	if ok {
		return c, nil
	}
	var r struct{ Tracks, Albums, Playlists spPage }
	off := make(chan []item, 1)
	if all {
		go func() { off <- officials(q) }()
	}
	if err := spotify("/search?limit=10&type="+url.QueryEscape(types)+"&q="+url.QueryEscape(q), &r); err != nil {
		return results{}, err
	}
	c = results{Tracks: r.Tracks.list()}
	if all {
		c.Albums, c.Playlists = r.Albums.list(), append(<-off, r.Playlists.list()...)
	}
	seaMu.Lock()
	if len(seaC) >= 60 {
		clear(seaC)
	}
	seaC[key] = c
	seaMu.Unlock()
	return c, nil
}

// Spotify hides its own playlists from apps (search and songs), but Sonos can
// play them: this is a list of the main ones, "id|title|other words to find them".
const official = `37i9dQZF1DX0Yxoavh5qJV|Christmas Hits|natale natalizie
37i9dQZF1DX6R7QUWePReA|Christmas Classics|natale natalizie classici
37i9dQZF1DX0A8zVl7p82B|Christmas Pop|natale natalizie
37i9dQZF1DX5D4gDh3HAsM|Christmas Jazz|natale natalizie cena
37i9dQZF1DWWvHBEQLnV1N|Christmas is Coming|natale natalizie
37i9dQZF1DX0HWhBzpBj05|Happy Holidays|natale christmas feste
37i9dQZF1DWYOLKtM77Hd7|Holiday Magic|natale christmas feste
37i9dQZF1DX5vMTfJy5XKE|New Music Holiday|natale christmas feste
37i9dQZF1DXdam5VrqMf3y|Spotify Singles: Holiday Collection|natale christmas feste
37i9dQZF1DX0MuOvUqmxDz|Country Christmas|natale natalizie
37i9dQZF1DX64iwDddhmfW|snow globe|natale christmas inverno
37i9dQZF1DWUNIrSzKgQbP|Winter Acoustic|inverno acustica
37i9dQZF1DX6wfQutivYYr|Hot Hits Italia|italiana italiane italiani
37i9dQZEVXbIQnj7RRhdSX|Top 50 - Italy|italia italiana classifica
37i9dQZEVXbJUPkgaWZcWG|Top Songs - Italy|italia italiana classifica
37i9dQZF1DWVQfeA9N7Q0g|Sanremo 2027|italia italiana festival
37i9dQZF1DWYZT753dwv7V|Sanremo: La Storia|italia italiana festival classici
37i9dQZF1DX3sDhLvLnzj8|Estate Mix 2026|italia italiana summer
37i9dQZF1DX572PAi3rtlM|Italian Sunset|italia italiana aperitivo
37i9dQZF1DX6gvUCtw1XOD|Napoli Centro|italia italiana napoletana
37i9dQZF1DX14EWeH2Pwf3|Plus Ultra|italia italiana rap
37i9dQZF1DWSxF6XNtQ9Rg|Hit Rap Italiane|italia italiana
37i9dQZF1DWXU2naFUn37x|Street Culto|italia italiana rap
37i9dQZF1DWVjDgOMO8jZl|RADAR Italia|italiana emergenti
37i9dQZF1DXcBWIGoYBM5M|Today’s Top Hits|classifica pop
37i9dQZEVXbMDoHDwVN2tF|Top 50 - Global|classifica mondo
37i9dQZF1DX4JAvHpjipBk|New Music Friday|novita nuove
37i9dQZF1DX7iB3RCnBnN4|BILLIONS CLUB|successi
37i9dQZF1DWSV3Tk4GO2fq|All Out 50s|anni 50
37i9dQZF1DWTJ7xPn4vNaz|All Out 70s|anni 70
37i9dQZF1DX4UtSsGT1Sbe|All Out 80s|anni 80
37i9dQZF1DXb57FjYWz00c|80s Hits|anni 80
37i9dQZF1DXbTxeAdrVG2l|All Out 90s|anni 90
37i9dQZF1DXahYW0fg0wyp|90s Video Hits|anni 90
37i9dQZF1DX4o1oenSJRJd|All Out 2000s|anni 2000
37i9dQZF1DX5Ejj0EkURtP|All Out 2010s|anni 2010
37i9dQZF1DXa2PvUpywmrr|Party Hits|festa
37i9dQZF1DXaXB8fQg7xif|Dance Party|festa ballare
37i9dQZF1DX0BcQWzuB7ZO|Dance Hits|festa ballare
37i9dQZF1DX8a1tdzq5tbM|Dance Classics|festa ballare
37i9dQZF1DWZQaaqNMbbXa|Dance Pop Hits|festa ballare
37i9dQZF1DX8tZsk68tuDw|Dance Rising|
37i9dQZF1DXa8NOEUWPn9W|Housewerk|house festa
37i9dQZF1DX6J5NfMJS675|TECHNO BUNKER|
37i9dQZF1DWVY4eLfA3XFQ|Tech House Operator|
37i9dQZF1DX4dyzvuaRJ0n|mint|dance elettronica
37i9dQZF1DXcZDD7cfEKhW|Pop Remix|festa
37i9dQZF1DX0Uv9tZ47pWo|Girls' Night|festa
37i9dQZF1DWTkIwO2HDifB|Funk Hits|festa
37i9dQZF1DX70TzPK5buVf|Funk Outta Here|
37i9dQZF1DX10zKzsJ2jva|Viva Latino|latina reggaeton
37i9dQZF1DWV45wt4bDgqJ|Latin Party Hits|latina festa
37i9dQZF1DX8SfyqmSFDwe|Old School Reggaeton|latina festa
37i9dQZF1DXan38dNVDdl4|Dancehall Official|
37i9dQZF1DX1gRalH1mWrP|Summer Hits 2026|estate
37i9dQZF1DX4zbZrYRGVam|Songs of Summer|estate
37i9dQZF1DX1BzILRveYHb|Sunny Day|estate sole
37i9dQZF1DWVqfgj8NZEp1|Coffee Table Jazz|cena sottofondo
37i9dQZF1DWV7EzJMK2FUI|Jazz in the Background|cena sottofondo
37i9dQZF1DX4wta20PHgwo|Late Night Jazz|cena sera
37i9dQZF1DXbITWG1ZJKYt|Jazz Classics|cena classici
37i9dQZF1DX0SM0LYsmbMT|Jazz Vibes|cena sottofondo
37i9dQZF1DWYxwmBaMqxsl|Rainy Day Jazz|pioggia sottofondo
37i9dQZF1DX5OepaGriAIm|Women of Jazz|donne cena
37i9dQZF1DX4WYpdgoIcn6|Chill Hits|aperitivo relax
37i9dQZF1DX889U0CL85jj|Chill Vibes|aperitivo relax
37i9dQZF1DX6VdMW310YC7|Chill Tracks|aperitivo relax
37i9dQZF1DX2UgsUIg75Vg|Chilled R&B|cena relax
37i9dQZF1DX2TRYkJECvfC|Deep House Relax|aperitivo
37i9dQZF1DX4E3UdUs7fUx|Afternoon Acoustic|acustica relax cena
37i9dQZF1DXdd3gw5QVjt9|Morning Acoustic|acustica mattina colazione
37i9dQZF1DWTwnEm1IYyoj|Soft Pop Hits|cena relax
37i9dQZF1DX50QitC6Oqtn|Love Pop|amore romantica cena
37i9dQZF1DX7gIoKXt0gmx|All The Feels|
37i9dQZF1DWU0ScTcjJBdj|Relax & Unwind|rilassante
37i9dQZF1DX1s9knjP51Oa|calm vibes|relax calma
37i9dQZF1DX3Ogo9pFvBkY|Ambient Relaxation|relax
37i9dQZF1DX4sWSpwq3LiO|Peaceful Piano|pianoforte relax sottofondo
37i9dQZF1DWWEJlAGA9gs0|Classical Essentials|classica
37i9dQZF1DWWQRwui0ExPn|lofi beats|studio relax
37i9dQZF1DX8Uebhn9wzrS|chill lofi study beats|studio
37i9dQZF1DWZeKCadgRdKQ|Deep Focus|studio concentrazione
37i9dQZF1DX8NTLI2TtZa6|Intense Studying|studio concentrazione
37i9dQZF1DX3PFzdbtx1Us|Music for Concentration|studio concentrazione
37i9dQZF1DWZd79rJ6a7lp|Sleep|dormire notte
37i9dQZF1DWZqd5JICZI0u|Peaceful Meditation|meditazione relax
37i9dQZF1DX9uKNf5jGX6m|Yoga & Meditation|meditazione relax
37i9dQZF1DXdPec7aLTmlC|Happy Hits!|felice allegra
37i9dQZF1DWVlYsZJXqdym|Happy Pop Hits|felice allegra
37i9dQZF1DX3rxVfibe1L0|Mood Booster|allegra buonumore
37i9dQZF1DX7KNKjOK0o75|Have a Great Day!|allegra mattina
37i9dQZF1DX9XIFQuFvzM4|Feelin' Good|allegra
37i9dQZF1DX1g0iEXLFycr|Feel Good Friday|allegra venerdi
37i9dQZF1DWSXBu5naYCM9|A Perfect Day|
37i9dQZF1DX4fpCWaHOned|Confidence Boost|
37i9dQZF1DWWMOmoXKqHTD|Songs to Sing in the Car|cantare karaoke viaggio auto macchina
37i9dQZF1DWSqmBTGDYngZ|Songs to Sing in the Shower|cantare karaoke doccia
37i9dQZF1DX8C9xQcOrE6T|Disney Hits|bambini cartoni
37i9dQZF1DWVCKO3xAlT1Q|Eurovision 2026|festival
37i9dQZF1DWXRqgorJj26U|Rock Classics|classici
37i9dQZF1DWWGFQLoP9qlv|Legendary|rock classici
37i9dQZF1DX1rVvRgjX59F|90s Rock Anthems|anni 90
37i9dQZF1DX99DRG9N39X3|10s Rock Anthems|anni 2010
37i9dQZF1DXd0ZFXhY0CRF|Women of Rock|donne
37i9dQZF1DX3LDIBRoaCDQ|Classic Punk|rock
37i9dQZF1DXasneILDRM7B|Pure Pop Punk|rock
37i9dQZF1DX5J7FIl4q56G|All New Metal|rock
37i9dQZF1DX2sUQwD7tbmL|Feel-Good Indie Rock|allegra
37i9dQZF1DXdbXrPNafg9d|All New Indie|
37i9dQZF1DWVmps5U8gHNv|Essential Folk|
37i9dQZF1DX1lVhptIYRda|Hot Country|
37i9dQZF1DX0XUsuxWHRQd|RapCaviar|hip-hop
37i9dQZF1DX9DdDM8wxK0Y|Hip-Hop Throwbacks|rap
37i9dQZF1DX4SBhb3fqCJd|RNB X|r&b
37i9dQZF1DX6VDO8a6cQME|I Love My '90s R&B|anni 90
37i9dQZF1DWUa8ZRTfalHk|Pop Rising|
37i9dQZF1DX11otjJ7crqp|All New Pop|novita
37i9dQZF1DX3WvGXE8FqYX|Women of Pop|donne
37i9dQZF1DX76Wlfdnj7AP|Beast Mode|palestra workout allenamento
37i9dQZF1DXdxcBWuJkbcy|Gym Hits|palestra workout allenamento
`

var (
	filler = " song songs canzone canzoni musica music playlist spotify di da del per the of e and "
	linkRe = regexp.MustCompile("(?:open\\.spotify\\.com/(?:intl-[a-z-]+/)?|spotify:)(playlist|album|track)[/:]([A-Za-z0-9]{22})")
	oeMu   sync.Mutex
	oeC    = map[string]item{}
)

// embed asks Spotify's public link service for title and cover.
func embed(kind, id string) (item, bool, error) {
	oeMu.Lock()
	c, ok := oeC[kind+id]
	oeMu.Unlock()
	if ok {
		return c, true, nil
	}
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://open.spotify.com/oembed?url=https://open.spotify.com/"+kind+"/"+id, nil)
	r, err := hc.Do(req)
	if err != nil {
		return item{}, false, errors.New("Spotify cannot be reached")
	}
	defer r.Body.Close()
	if r.StatusCode == 404 || r.StatusCode == 400 {
		return item{}, false, nil
	}
	var d struct {
		Title string `json:"title"`
		Art   string `json:"thumbnail_url"`
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&d) != nil {
		return item{}, false, errors.New("Spotify cannot be reached")
	}
	c = item{ID: id, Title: d.Title, Art: d.Art}
	oeMu.Lock()
	if len(oeC) >= 300 {
		clear(oeC)
	}
	oeC[kind+id] = c
	oeMu.Unlock()
	return c, true, nil
}

func officials(q string) []item {
	var words []string
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(filler, " "+w+" ") {
			words = append(words, w)
		}
	}
	hit := func(text string) bool {
		text = " " + strings.NewReplacer("-", " ", ":", " ").Replace(strings.ToLower(text))
		for _, w := range words {
			if !strings.Contains(text, " "+w) {
				return false
			}
		}
		return true
	}
	var first, rest []item
	if len(words) > 0 {
		for _, l := range strings.Split(strings.TrimSpace(official), "\n") {
			f := strings.SplitN(l, "|", 3)
			it := item{ID: f[0], Title: f[1], Artist: "Spotify"}
			if hit(f[1]) {
				first = append(first, it)
			} else if hit(f[1] + " " + f[2]) {
				rest = append(rest, it)
			}
		}
	}
	all := append(first, rest...)
	all = all[:min(len(all), 12)]
	gone := make([]bool, len(all))
	var wg sync.WaitGroup
	for i := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, ok, err := embed("playlist", all[i].ID)
			if ok {
				all[i].Title, all[i].Art = c.Title, c.Art
			}
			gone[i] = !ok && err == nil // Spotify removed it
		}()
	}
	wg.Wait()
	out := []item{}
	for i := range all {
		if !gone[i] {
			out = append(out, all[i])
		}
	}
	return out
}

type wrapped struct {
	Items []struct {
		Item  *spTrack `json:"item"`
		Track *spTrack `json:"track"`
	} `json:"items"`
	Next string `json:"next"`
}

func (w wrapped) list() []item {
	out := []item{}
	for _, x := range w.Items {
		t := x.Item
		if t == nil {
			t = x.Track
		}
		if t != nil && idRe.MatchString(t.ID) && (t.Type == "" || t.Type == "track") {
			out = append(out, t.item())
		}
	}
	return out
}

// ---------- playback by the admin ----------

func addContainer(ip, kind, id string, pos int) error {
	pre, class := "1006206c", "object.container.playlistContainer"
	if kind == "album" {
		pre, class = "1004206c", "object.container.album.musicAlbum"
	}
	oid := pre + "spotify%3a" + kind + "%3a" + id
	_, err := enqueue(ip, "x-rincon-cpcontainer:"+oid, didl(oid, class), pos)
	return err
}

func likedIDs() ([]string, error) {
	var ids []string
	for off := 0; off < 300; off += 50 {
		var w wrapped
		if err := spotify("/me/tracks?limit=50&offset="+strconv.Itoa(off), &w); err != nil {
			return nil, err
		}
		for _, i := range w.list() {
			ids = append(ids, i.ID)
		}
		if w.Next == "" {
			break
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("no liked songs")
	}
	return ids, nil
}

func adminPlay(kind, id, name, mode string, shuffle bool) (string, error) {
	var liked []string
	if kind == "liked" {
		var err error
		if liked, err = likedIDs(); err != nil {
			return "", err
		}
	} else if !idRe.MatchString(id) {
		return "", errors.New("invalid song")
	}
	if shuffle {
		mrand.Shuffle(len(liked), func(i, j int) { liked[i], liked[j] = liked[j], liked[i] })
	}
	jamMu.Lock()
	defer jamMu.Unlock()
	defer func() { refresh(true) }()
	sp, err := current()
	if err != nil {
		return "", err
	}
	ip := sp.Coord
	if kind == "track" {
		s := refresh(true)
		pos := 0
		if s.fromQ {
			pos = s.track + 1
		}
		at, err := enqueue(ip, trackURI(id), trackMeta(id), pos)
		if err != nil {
			return "", err
		}
		return "Now playing", playQueue(sp, coordID(sp), at)
	}
	if mode != "now" {
		if kind == "liked" {
			return "", errors.New("too many songs to queue: play them instead")
		}
		s := refresh(true)
		pos, _, err := slot(s, ip, mode == "next")
		if err != nil {
			return "", err
		}
		_, before, err := browse(ip, 0, 1)
		if err != nil {
			return "", err
		}
		if err := addContainer(ip, kind, id, pos); err != nil {
			return "", err
		}
		_, after, err := browse(ip, 0, 1)
		if err != nil {
			return "", err
		}
		if pos == 0 {
			pos = before + 1
		}
		for at := pos; at < pos+after-before; at += 100 { // these songs are queue too
			q, _, err := browse(ip, at-1, min(100, pos+after-before-at))
			if err != nil {
				return "", err
			}
			for _, i := range q {
				wishes = append(wishes, wish{id: i.ID, by: "the host"})
			}
		}
		if s.Status == "STOPPED" || s.Status == "" {
			return "Here we go!", playQueue(sp, coordID(sp), pos)
		}
		return fmt.Sprintf("%d songs queued", after-before), nil
	}
	if _, err := avt(ip, "RemoveAllTracksFromQueue"); err != nil {
		return "", err
	}
	wishes = nil
	playing = name
	fillGen++
	if kind == "liked" {
		err = enqueueStart(ip, liked)
	} else {
		err = addContainer(ip, kind, id, 0)
	}
	if err != nil {
		return "", err
	}
	if shuffle && kind != "liked" {
		if err := shuffleQueue(ip); err != nil {
			return "", err
		}
	}
	return "Now playing", playQueue(sp, coordID(sp), 1)
}

// The queue is really shuffled (not Sonos "shuffle"), so guests' requests
// stay in the right place.
func shuffleQueue(ip string) error {
	var ids []string
	for start := 0; start < 500; start += 100 {
		q, total, err := browse(ip, start, 100)
		if err != nil {
			return err
		}
		for _, i := range q {
			if i.ID != "" {
				ids = append(ids, i.ID)
			}
		}
		if start+100 >= total || len(q) == 0 {
			break
		}
	}
	if len(ids) < 2 {
		return nil
	}
	mrand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	if _, err := avt(ip, "RemoveAllTracksFromQueue"); err != nil {
		return err
	}
	return enqueueStart(ip, ids)
}

func control(a, id string, n int) error {
	jamMu.Lock()
	defer jamMu.Unlock()
	defer func() { refresh(true) }()
	sp, err := current()
	if err != nil {
		return err
	}
	ip := sp.Coord
	switch a {
	case "play":
		s := refresh(true)
		if !s.fromQ && s.Now == nil {
			return playQueue(sp, coordID(sp), 1)
		}
		_, err = avt(ip, "Play", "Speed", "1")
	case "pause":
		_, err = avt(ip, "Pause")
	case "next":
		_, err = avt(ip, "Next")
	case "prev":
		_, err = avt(ip, "Previous")
	case "vol":
		_, err = soap(sp.IP, "/MediaRenderer/RenderingControl/Control", "RenderingControl", "SetVolume", "InstanceID", "0", "Channel", "Master", "DesiredVolume", strconv.Itoa(max(0, min(100, n))))
	case "seek":
		// the song may have ended meanwhile: never move inside a different one
		s := refresh(true)
		if s.Error != "" {
			return errors.New(s.Error)
		}
		if s.Now == nil || s.Dur < 1 || s.Now.ID != id {
			return errors.New("the song has changed")
		}
		n = max(0, min(s.Dur-1, n))
		if _, err = avt(ip, "Seek", "Unit", "REL_TIME", "Target", fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)); err != nil {
			return err
		}
		// Sonos reports the old position for a moment: wait, or the slider would jump back
		for range 8 {
			if r, e := avt(ip, "GetPositionInfo"); e == nil {
				if d := secs(field(r, "RelTime")) - n; d > -3 && d < 4 {
					break
				}
			}
			time.Sleep(150 * time.Millisecond)
		}
	case "unqueue": // removes requests only: the current song and the playlist stay
		s := refresh(true)
		if s.Error != "" {
			return errors.New(s.Error)
		}
		if !s.fromQ {
			return errors.New("the queue is already empty")
		}
		q, _, e := browse(ip, s.track, len(wishes)+1)
		if e != nil {
			return e
		}
		k := markQueued(q)
		if k == 0 {
			return errors.New("the queue is already empty")
		}
		if _, err = avt(ip, "RemoveTrackRangeFromQueue", "UpdateID", "0", "StartingIndex", strconv.Itoa(s.track+1), "NumberOfTracks", strconv.Itoa(k)); err != nil {
			return err
		}
		wishes = slices.DeleteFunc(wishes, func(w wish) bool { return !w.played })
	case "clear":
		_, err = avt(ip, "RemoveAllTracksFromQueue")
		wishes, active, playing = nil, false, ""
		fillGen++
	case "jump", "remove":
		// the queue may have moved on meanwhile: check that it is the same song
		q, _, e := browse(ip, max(0, n-1), 1)
		if e != nil {
			return e
		}
		if n < 1 || len(q) != 1 || q[0].ID != id {
			return errors.New("the queue has changed, try again")
		}
		if a == "jump" {
			return playQueue(sp, coordID(sp), n)
		}
		if k := n - last.track - 1; last.fromQ && k >= 0 && k < last.Queued {
			q[0].By = last.Queue[k].By
		}
		_, err = avt(ip, "RemoveTrackFromQueue", "ObjectID", "Q:0/"+strconv.Itoa(n), "UpdateID", "0")
		for i, w := range wishes {
			if err == nil && w.id == id && q[0].By != "" {
				wishes = append(wishes[:i], wishes[i+1:]...)
				break
			}
		}
	default:
		err = errors.New("unknown command")
	}
	return err
}

// ---------- HTTP ----------

func adminToken() string {
	m := hmac.New(sha256.New, []byte(getCfg().Secret))
	m.Write([]byte("admin:" + pin))
	return hex.EncodeToString(m.Sum(nil))
}

func isAdmin(r *http.Request) bool {
	c, err := r.Cookie("jam")
	return err == nil && hmac.Equal([]byte(c.Value), []byte(adminToken()))
}

var (
	triesMu sync.Mutex
	tries   []time.Time
)

// at most 8 wrong PINs every 5 minutes, overall
func pinBlocked() bool {
	triesMu.Lock()
	defer triesMu.Unlock()
	for len(tries) > 0 && time.Since(tries[0]) > 5*time.Minute {
		tries = tries[1:]
	}
	return len(tries) >= 8
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(400)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}

type input struct {
	Pin, ID, Name, Type, Mode, A, URL, ClientID string
	N                                           int
	Shuffle                                     bool
}

func api(admin bool, method string, f func(r *http.Request, in input) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.WriteHeader(405)
			return
		}
		if admin && !isAdmin(r) {
			w.WriteHeader(401)
			return
		}
		var in input
		if method == "POST" {
			// a header that another site cannot send without CORS
			if r.Header.Get("X-Jam") != "1" {
				w.WriteHeader(403)
				return
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
				reply(w, nil, errors.New("invalid request"))
				return
			}
		}
		v, err := f(r, in)
		reply(w, v, err)
	}
}

// remember stores a cookie for 400 days (the browsers' maximum). The server writes it
// because Safari deletes those written by the page after 7 days.
func remember(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: name == "jam", SameSite: http.SameSiteLaxMode, MaxAge: 400 * 86400})
}

func okMsg(m string) map[string]string { return map[string]string{"ok": m} }

func home(r *http.Request) string {
	if publicURL != "" {
		return publicURL
	}
	return "http://" + r.Host
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-qr" {
		fmt.Print(qrSVG(os.Args[2]))
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "-health" {
		_, port, _ := net.SplitHostPort(listen)
		if r, err := hc.Get("http://127.0.0.1:" + port + "/health"); err != nil || r.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	if pin == "" || pin == "change-me" {
		log.Fatal("choose your own ADMIN_PIN")
	}
	loadCfg()
	go watch()
	mux := http.NewServeMux()
	tag := func(b []byte) string { h := sha256.Sum256(b); return "\"" + hex.EncodeToString(h[:8]) + "\"" }
	etag := tag(page)
	// dress puts the chosen look and colours in the page, so it is right from the start
	dress := func(look, col string) []byte {
		cls, th := "c-"+col, "#121212"
		if look == "vinile" {
			cls, th = "neo "+cls, hexOf(tints[col].base)
		}
		s := page
		for _, x := range [][2]string{
			{"class=\"c-" + firstColor + "\"", "class=\"" + cls + "\""},
			{"name=\"theme-color\" content=\"#121212\"", "name=\"theme-color\" content=\"" + th + "\""},
			{"/icon-180.png", "/icon-180.png?" + col}, {"/icon-192.png", "/icon-192.png?" + col},
		} {
			s = bytes.Replace(s, []byte(x[0]), []byte(x[1]), 1)
		}
		return s
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		body := dress(lookName(), colorName())
		w.Header().Set("ETag", tag(body))
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if isAdmin(r) { // every visit renews it
			remember(w, "jam", adminToken())
		}
		if c, err := r.Cookie("jamme"); err == nil && strings.HasPrefix(c.Value, "n:") && len(c.Value) < 400 {
			remember(w, "jamme", c.Value)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "no-cache")
		json.NewEncoder(w).Encode(manifest(strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "it")))
	})
	for _, n := range []int{180, 192, 512} {
		mux.HandleFunc(fmt.Sprintf("GET /icon-%d.png", n), func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "max-age=604800")
			icon(w, n)
		})
	}
	mux.HandleFunc("GET /qr.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-cache")
		q := qrSVG(home(r))
		if lookName() == "vinile" { // centre logo in the look's accent colour
			q = strings.Replace(q, "#1ed760", hexOf(tints[colorName()].acc), 1)
		}
		io.WriteString(w, q)
	})
	h := func(p string, admin bool, method string, f func(*http.Request, input) (any, error)) {
		mux.HandleFunc(p, api(admin, method, f))
	}
	// with the Jam closed guests see and touch nothing; the admin carries on as before
	shut := func(r *http.Request) bool { return getCfg().Closed && !isAdmin(r) }
	errShut := errors.New("the Jam is over for now")
	h("/api/guests", true, "POST", func(_ *http.Request, in input) (any, error) {
		if in.Mode != "open" && in.Mode != "closed" {
			return nil, errors.New("invalid choice")
		}
		setCfg(func(c *config) { c.Closed = in.Mode == "closed" })
		if in.Mode == "closed" {
			return okMsg("Jam closed to guests"), nil
		}
		return okMsg("Jam open to guests again"), nil
	})
	h("/api/state", false, "GET", func(r *http.Request, _ input) (any, error) {
		s := state{Queue: []item{}}
		if shut(r) {
		} else if jamMu.TryLock() {
			s = refresh(false)
			jamMu.Unlock()
		} else {
			pubMu.Lock()
			s = pub
			pubMu.Unlock()
		}
		s.Spotify = getCfg().Refresh != ""
		return struct {
			state
			Admin bool   `json:"admin"`
			Home  string `json:"home"`
			Look  string `json:"look"`
			Color string `json:"color"`
			Shut  bool   `json:"closed"`
			V     string `json:"v"` // page version: when it changes, open apps reload
		}{s, isAdmin(r), home(r), lookName(), colorName(), getCfg().Closed, etag}, nil
	})
	h("/api/search", false, "GET", func(r *http.Request, _ input) (any, error) {
		if shut(r) {
			return nil, errShut
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if m := linkRe.FindStringSubmatch(q); m != nil && len(q) < 400 && isAdmin(r) {
			c, ok, err := embed(m[1], m[2])
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, errors.New("link not found: the playlist may be private")
			}
			o := results{Tracks: []item{}, Link: true}
			switch m[1] {
			case "track":
				o.Tracks = append(o.Tracks, c)
			case "album":
				o.Albums = []item{c}
			default:
				o.Playlists = []item{c}
			}
			return o, nil
		}
		if len(q) < 2 || len(q) > 100 {
			return results{Tracks: []item{}}, nil
		}
		if k := r.URL.Query().Get("kind"); k != "" && isAdmin(r) { // one kind only, in pages of 10
			if k != "track" && k != "album" && k != "playlist" {
				return nil, errors.New("invalid type")
			}
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			var p struct{ Tracks, Albums, Playlists spPage }
			err := spotify("/search?limit=10&type="+k+"&offset="+strconv.Itoa(min(990, max(0, off)))+"&q="+url.QueryEscape(q), &p)
			var top []item
			if k == "playlist" && off <= 0 && err == nil {
				top = officials(q)
			}
			l := append(append(append(top, p.Tracks.list()...), p.Albums.list()...), p.Playlists.list()...)
			return map[string]any{"items": l, "more": p.Tracks.Next+p.Albums.Next+p.Playlists.Next != ""}, err
		}
		return search(q, r.URL.Query().Get("all") == "1" && isAdmin(r))
	})
	h("/api/add", false, "POST", func(r *http.Request, in input) (any, error) {
		if shut(r) {
			return nil, errShut
		}
		if !idRe.MatchString(in.ID) {
			return nil, errors.New("invalid song")
		}
		by := []rune(strings.TrimSpace(in.Name))
		if len(by) == 0 {
			by = []rune("a guest")
		}
		m, err := addWish(in.ID, string(by[:min(len(by), 24)]), in.Mode == "next")
		return okMsg(m), err
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		api(false, "POST", func(_ *http.Request, in input) (any, error) {
			if pinBlocked() {
				return nil, errors.New("too many attempts, try again in a few minutes")
			}
			if subtle.ConstantTimeCompare([]byte(in.Pin), []byte(pin)) != 1 {
				triesMu.Lock()
				tries = append(tries, time.Now())
				triesMu.Unlock()
				return nil, errors.New("wrong PIN")
			}
			remember(w, "jam", adminToken())
			return okMsg("Hello!"), nil
		})(w, r)
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		api(false, "POST", func(_ *http.Request, in input) (any, error) {
			name := []rune(strings.TrimSpace(in.Name))
			remember(w, "jamme", "n:"+url.PathEscape(string(name[:min(len(name), 24)])))
			return okMsg(""), nil
		})(w, r)
	})
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "jam", Path: "/", MaxAge: -1})
		reply(w, okMsg("Signed out"), nil)
	})
	h("/api/speakers", true, "GET", func(r *http.Request, _ input) (any, error) {
		s := getSpeakers(r.URL.Query().Get("scan") == "1")
		if s == nil {
			s = []speaker{}
		}
		return s, nil
	})
	h("/api/speaker", true, "POST", func(_ *http.Request, in input) (any, error) {
		for _, s := range getSpeakers(false) {
			if s.ID == in.ID {
				jamMu.Lock()
				defer jamMu.Unlock()
				if getCfg().Speaker != in.ID {
					old, err := current()
					moved := err == nil && moveMusic(old, s)
					setCfg(func(c *config) { c.Speaker = in.ID })
					if moved {
						refresh(true)
						return okMsg("The music moves to " + s.Name), nil
					}
					wishes, active, playing = nil, false, ""
					fillGen++
				}
				refresh(true)
				return okMsg("Connected to " + s.Name), nil
			}
		}
		return nil, errors.New("Sonos not found")
	})
	h("/api/look", true, "POST", func(_ *http.Request, in input) (any, error) {
		_, isColor := tints[in.Mode]
		if !isColor && in.Mode != "vinile" && in.Mode != "classico" {
			return nil, errors.New("invalid look")
		}
		setCfg(func(c *config) {
			if isColor { // picking a colour also means picking Vinyl
				c.Look, c.Color = "vinile", in.Mode
			} else {
				c.Look = in.Mode
			}
		})
		return okMsg(""), nil
	})
	h("/api/ctl", true, "POST", func(_ *http.Request, in input) (any, error) {
		return okMsg(""), control(in.A, in.ID, in.N)
	})
	h("/api/play", true, "POST", func(_ *http.Request, in input) (any, error) {
		switch in.Type {
		case "track", "album", "playlist", "liked":
			name := []rune(strings.TrimSpace(in.Name))
			m, err := adminPlay(in.Type, in.ID, string(name[:min(len(name), 80)]), in.Mode, in.Shuffle)
			return okMsg(m), err
		}
		return nil, errors.New("invalid type")
	})
	h("/api/playlists", true, "GET", func(r *http.Request, _ input) (any, error) {
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var p spPage
		err := spotify("/me/playlists?limit=50&offset="+strconv.Itoa(max(0, off)), &p)
		return map[string]any{"items": p.list(), "more": p.Next != ""}, err
	})
	h("/api/tracks", true, "GET", func(r *http.Request, _ input) (any, error) {
		q := r.URL.Query()
		off, _ := strconv.Atoi(q.Get("offset"))
		tail := "?limit=50&offset=" + strconv.Itoa(max(0, off))
		id := q.Get("id")
		if q.Get("type") != "liked" && !idRe.MatchString(id) {
			return nil, errors.New("invalid item")
		}
		switch q.Get("type") {
		case "album":
			var p spPage
			err := spotify("/albums/"+id+"/tracks"+tail, &p)
			return map[string]any{"items": p.list(), "more": p.Next != ""}, err
		case "playlist":
			var p wrapped
			err := spotify("/playlists/"+id+"/items"+tail, &p)
			if err != nil && strings.HasPrefix(id, "37i9dQZ") {
				return map[string]any{"items": []item{}, "note": "Spotify does not list the songs of its own playlists, but you can play it."}, nil
			}
			return map[string]any{"items": p.list(), "more": p.Next != ""}, err
		case "liked":
			var p wrapped
			err := spotify("/me/tracks"+tail, &p)
			return map[string]any{"items": p.list(), "more": p.Next != ""}, err
		}
		return nil, errors.New("invalid type")
	})
	h("/api/spotify/start", true, "POST", func(_ *http.Request, in input) (any, error) {
		id := strings.TrimSpace(in.ClientID)
		if id == "" {
			id = getCfg().ClientID
		}
		if ok, _ := regexp.MatchString("^[0-9a-f]{32}\\z", id); !ok {
			return nil, errors.New("invalid Client ID: it has 32 characters")
		}
		tokMu.Lock()
		defer tokMu.Unlock()
		setCfg(func(c *config) {
			if c.ClientID != id {
				c.ClientID, c.Refresh = id, ""
			}
		})
		verifier, oaState = randStr(), randStr()
		sum := sha256.Sum256([]byte(verifier))
		return map[string]string{"url": "https://accounts.spotify.com/authorize?" + url.Values{
			"client_id": {id}, "response_type": {"code"}, "redirect_uri": {redirectURI}, "state": {oaState},
			"scope":                 {"playlist-read-private playlist-read-collaborative user-library-read"},
			"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		}.Encode()}, nil
	})
	h("/api/spotify/finish", true, "POST", func(_ *http.Request, in input) (any, error) {
		u, err := url.Parse(strings.TrimSpace(in.URL))
		if err != nil {
			return nil, errors.New("invalid address")
		}
		q := u.Query()
		tokMu.Lock()
		defer tokMu.Unlock()
		if q.Get("code") == "" || oaState == "" || q.Get("state") != oaState {
			return nil, errors.New("address invalid or expired: repeat from step 2")
		}
		err = tokenCall(url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {redirectURI}, "client_id": {getCfg().ClientID}, "code_verifier": {verifier}})
		if err == nil {
			oaState = ""
		}
		return okMsg("Spotify connected"), err
	})
	srv := &http.Server{Addr: listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Print("Jam listening on ", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}

// ---------- QR ----------
// Up to 32 characters: version 3 level Q (2 blocks), which survives the centre symbol.
// Beyond that: version 4-5 level L, without the symbol.

func qrSVG(s string) string {
	v, words, n, blocks, format := 2, 34, 18, 2, 0x355F // level Q, mask 0
	logo := len(s) <= 32
	if !logo {
		v, words, n, blocks, format = 3, 80, 20, 1, 0x77C4 // level L, mask 0
		if len(s) > 78 {
			v, words, n = 4, 108, 26
		}
	}
	if len(s)+2 > words {
		return "<svg xmlns=\"http://www.w3.org/2000/svg\"/>"
	}
	var bits []bool
	put := func(x, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, x>>i&1 == 1)
		}
	}
	put(4, 4)
	put(len(s), 8)
	for i := 0; i < len(s); i++ {
		put(int(s[i]), 8)
	}
	put(0, 4)
	for pad := 0xEC; len(bits) < words*8; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	data := make([]byte, words)
	for i, b := range bits {
		if b {
			data[i/8] |= 128 >> (i % 8)
		}
	}
	mul := func(a, b byte) byte {
		var r byte
		for ; b > 0; b >>= 1 {
			if b&1 == 1 {
				r ^= a
			}
			c := a & 128
			a <<= 1
			if c != 0 {
				a ^= 0x1D
			}
		}
		return r
	}
	gen := make([]byte, n)
	gen[n-1] = 1
	root := byte(1)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			gen[j] = mul(gen[j], root)
			if j+1 < n {
				gen[j] ^= gen[j+1]
			}
		}
		root = mul(root, 2)
	}
	per := words / blocks
	ecc := make([][]byte, blocks)
	for k := range ecc {
		rem := make([]byte, n)
		for _, b := range data[k*per : (k+1)*per] {
			f := b ^ rem[0]
			copy(rem, rem[1:])
			rem[n-1] = 0
			for j := range rem {
				rem[j] ^= mul(gen[j], f)
			}
		}
		ecc[k] = rem
	}
	bits = bits[:0]
	for i := 0; i < per; i++ {
		for k := range ecc {
			put(int(data[k*per+i]), 8)
		}
	}
	for i := 0; i < n; i++ {
		for k := range ecc {
			put(int(ecc[k][i]), 8)
		}
	}
	size := 21 + 4*v
	var m, used [37][37]bool
	set := func(x, y int, b bool) {
		if x >= 0 && y >= 0 && x < size && y < size {
			m[y][x], used[y][x] = b, true
		}
	}
	for i := 0; i < size; i++ {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	box := func(cx, cy, r int) {
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				d := max(dx, -dx, dy, -dy)
				set(cx+dx, cy+dy, d != 2 && d != 4 || r == 2 && d == 2)
			}
		}
	}
	box(3, 3, 4)
	box(size-4, 3, 4)
	box(3, size-4, 4)
	if v > 0 {
		box(size-7, size-7, 2)
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				set(size-7+dx, size-7+dy, dx == 0 && dy == 0)
			}
		}
	}
	for i := 0; i < 15; i++ {
		b := format>>i&1 == 1
		switch {
		case i < 6:
			set(8, i, b)
		case i < 8:
			set(8, i+1, b)
		case i == 8:
			set(7, 8, b)
		default:
			set(14-i, 8, b)
		}
		if i < 8 {
			set(size-1-i, 8, b)
		} else {
			set(8, size-15+i, b)
		}
	}
	set(8, size-8, true)
	k := 0
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for t := 0; t < size; t++ {
			y := t
			if (right+1)&2 == 0 {
				y = size - 1 - t
			}
			for x := right; x > right-2; x-- {
				if !used[y][x] {
					b := k < len(bits) && bits[k]
					k++
					m[y][x] = b != ((x+y)%2 == 0)
				}
			}
		}
	}
	var o strings.Builder
	fmt.Fprintf(&o, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><path fill="#fff" d="M0 0h%dv%dH0z"/><g transform="translate(4 4)" fill="#121212">`, size+8, size+8, size+8, size+8)
	for _, p := range [][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		fmt.Fprintf(&o, `<rect x="%d.5" y="%d.5" width="6" height="6" rx="1.8" fill="none" stroke="#121212"/><rect x="%d" y="%d" width="3" height="3" rx=".9"/>`, p[0], p[1], p[0]+2, p[1]+2)
	}
	c := size / 2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			eye := (x < 7 || x >= size-7) && y < 7 || x < 7 && y >= size-7
			mid := logo && (x-c)*(x-c)+(y-c)*(y-c) <= 12
			if m[y][x] && !eye && !mid {
				fmt.Fprintf(&o, `<circle cx="%d.5" cy="%d.5" r=".46"/>`, x, y)
			}
		}
	}
	if logo {
		fmt.Fprintf(&o, `<g transform="translate(%d.5 %d.5)"><circle r="3.1" fill="#1ed760"/><path fill="none" stroke="#121212" stroke-width=".7" stroke-linecap="round" d="M-1.5-.4v.8M-.5-1.3v2.600M.5-.7v1.400M1.500-1v2"/></g>`, c, c)
	}
	return o.String() + "</g></svg>"
}
