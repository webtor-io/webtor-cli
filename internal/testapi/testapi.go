// Package testapi is an in-process fake of the webtor API used by the CLI's
// testscript suite. One handler serves both error dialects: Mode "webui"
// answers with the {"error":{code,message,reason}} envelope, requires a Bearer key
// and offers the account surface incl. the device flow; Mode "restapi"
// answers with rest-api's bare-string errors and only the resource surface.
package testapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	SintelID = "08ada5a7a6183aae1e09d831df6748d566095a10"
	// PrivateID is a private torrent this account has no record of: GET
	// /resource/<PrivateID> refuses with private_torrent, reason no_record.
	PrivateID = "0123456789abcdef0123456789abcdef01234567"
	// OwnedPrivateID is a private torrent this account added: it answers
	// like SintelID, with "private":true on the resource.
	OwnedPrivateID = "0123456789abcdef0123456789abcdef01234568"
	// ClipID is a link (the link class prefix) the library lists as a clip.
	ClipID   = "a71016d624820000000000000000000000000001"
	ValidKey = "99999999-8888-7777-6666-555555555555"
	// FileBytes is the /dl payload. Newline-terminated lines so testscript
	// txtar files (which always end with a newline) can hold exact prefixes
	// of it for resume tests.
	FileBytes = "line1\nline2\nline3\n"
)

type Server struct {
	Mode string // "webui" or "restapi"
	// ConfirmAfter is how many device/token polls answer pending before the
	// key is delivered.
	ConfirmAfter int
	// Legacy is a web-ui that predates library sections and collections:
	// library items carry no source, media or collections, type takes only
	// all, movies or series, collection= is ignored and /collections does
	// not exist.
	Legacy bool

	mu          sync.Mutex
	polls       int
	library     map[string]bool
	pledged     map[string]int // resource -> status polls served
	collections []*collection
}

var hexIDRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

func New(mode string) *Server {
	return &Server{Mode: mode, ConfirmAfter: 1, library: map[string]bool{}, pledged: map[string]int{}}
}

func (s *Server) fail(w http.ResponseWriter, status int, code, msg string) {
	s.failReason(w, status, code, "", msg)
}

// failReason is fail with a reason refining the code; the web-ui envelope
// leaves an empty reason out.
func (s *Server) failReason(w http.ResponseWriter, status int, code, reason, msg string) {
	w.WriteHeader(status)
	if s.Mode == "webui" {
		e := map[string]string{"code": code, "message": msg}
		if reason != "" {
			e["reason"] = reason
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": e})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if s.Mode == "webui" {
		if p == "/device/code" || p == "/device/token" {
			s.device(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+ValidKey {
			s.fail(w, 401, "unauthorized", "missing or invalid API key")
			return
		}
	}
	id := SintelID
	if rest, ok := strings.CutPrefix(p, "/resource/"+OwnedPrivateID); ok {
		// The owned private torrent is Sintel under its own id.
		id, p = OwnedPrivateID, "/resource/"+SintelID+rest
	} else if rest, ok := strings.CutPrefix(p, "/resource/"+PrivateID+"/"); ok {
		// Once added, PrivateID's files are Sintel's; its exact GET still refuses.
		p = "/resource/" + SintelID + "/" + rest
	}
	switch {
	case r.Method == "POST" && (p == "/resource/" || p == "/resource"):
		s.addResource(w, r)
	case r.Method == "GET" && p == "/resource/"+PrivateID:
		s.failReason(w, 403, "private_torrent", "no_record", "fake refusal private_torrent")
	case r.Method == "GET" && p == "/resource/"+SintelID:
		extra := ""
		if id == OwnedPrivateID {
			extra = `,"private":true`
		}
		s.writeResource(w, id, "Sintel", extra)
	case r.Method == "GET" && p == "/resource/"+SintelID+"/list":
		s.list(w, r)
	case r.Method == "GET" && strings.HasPrefix(p, "/resource/"+SintelID+"/export/"):
		s.export(w, r, strings.TrimPrefix(p, "/resource/"+SintelID+"/export/"))
	case strings.HasPrefix(p, "/dl/"):
		s.download(w, r)
	case s.Mode == "webui" && strings.HasPrefix(p, "/library"):
		s.libraryHandler(w, r)
	case s.Mode == "webui" && (p == "/collections" || strings.HasPrefix(p, "/collections/")):
		if s.Legacy {
			http.NotFound(w, r) // no route: gin's own plain-text 404
			return
		}
		s.collectionsHandler(w, r)
	case s.Mode == "webui" && strings.HasPrefix(p, "/vault"):
		s.vault(w, r)
	case s.Mode == "webui" && p == "/profile":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id": "3fa85f64-5717-4562-b3fc-2c963f66afa6", "email": "user@example.com",
			"tier":     map[string]any{"id": 1, "name": "Pro"},
			"settings": map[string]any{"show_adult": false},
			"scopes":   []string{"api:read", "api:write"},
		})
	default:
		s.fail(w, 404, "not_found", "resource not found")
	}
}

// writeResource writes Sintel's descriptor under id and name; extra is
// spliced into the object as more fields.
func (s *Server) writeResource(w http.ResponseWriter, id, name, extra string) {
	_, _ = w.Write([]byte(`{"id":"` + id + `","name":"` + name + `","magnet_uri":"magnet:?xt=urn:btih:` + id + `","multi_file":true,"size":734003200,"files_count":2` + extra + `}`))
}

// addResource stores anything as Sintel, except two kinds of body: a
// "private:<code>[:<reason>]" body is refused with that code and reason, and
// a magnet of PrivateID or OwnedPrivateID needs its own tr= to be accepted.
func (s *Server) addResource(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	if len(b) == 0 {
		s.fail(w, 400, "bad_request", "empty body")
		return
	}
	body := strings.TrimSpace(string(b))
	if spec, ok := strings.CutPrefix(body, "private:"); ok {
		code, reason, _ := strings.Cut(spec, ":")
		status := 422
		if code == "private_verify_unavailable" {
			w.Header().Set("Retry-After", "5")
			status = 503
		}
		s.failReason(w, status, code, reason, "fake refusal "+code)
		return
	}
	q, _ := url.ParseQuery(strings.TrimPrefix(body, "magnet:?"))
	if id := strings.TrimPrefix(q.Get("xt"), "urn:btih:"); id == PrivateID || id == OwnedPrivateID {
		if q.Get("tr") == "" {
			s.failReason(w, 422, "private_magnet", "", "fake refusal private_magnet")
			return
		}
		s.writeResource(w, id, "Private", `,"private":true,"verified":"accepted"`)
		return
	}
	s.writeResource(w, SintelID, "Sintel", "")
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("limit") == "" {
		// The SDK promises an explicit limit on every call; a missing one is
		// a regression worth failing loudly in scripts.
		s.fail(w, 400, "bad_request", "test server requires an explicit limit")
		return
	}
	// Listing sizes match what /dl actually serves — the CLI's resume and
	// already-complete checks compare local files against them.
	_, _ = fmt.Fprintf(w, `{"id":"root","path":"/","type":"directory","size":%d,"items":[
		{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"Sintel.mkv","path":"/Sintel/Sintel.mkv","type":"file","size":%d,"media_format":"video","mime_type":"video/x-matroska","ext":"mkv","index":0},
		{"id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"poster.jpg","path":"/Sintel/poster.jpg","type":"file","size":%d,"media_format":"image","index":1}],"items_count":2}`,
		2*len(FileBytes), len(FileBytes), len(FileBytes))
}

var contentIDRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9]+)$`)

func (s *Server) export(w http.ResponseWriter, r *http.Request, cid string) {
	base := "http://" + r.Host
	exports := map[string]any{
		"download": map[string]any{"url": base + "/dl/" + cid, "meta": map[string]any{"cache": true}},
	}
	if q := r.URL.Query().Get("types"); q == "" || strings.Contains(q, "stream") {
		exports["stream"] = map[string]any{"url": base + "/hls/index.m3u8"}
	}
	var src map[string]any
	switch cid {
	case "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "0":
		src = map[string]any{"id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "name": "Sintel.mkv", "path": "/Sintel/Sintel.mkv",
			"type": "file", "size": len(FileBytes), "media_format": "video"}
	case "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "1":
		src = map[string]any{"id": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "name": "poster.jpg", "path": "/Sintel/poster.jpg",
			"type": "file", "size": len(FileBytes), "media_format": "image"}
	case "root":
		src = map[string]any{"id": "root", "name": "Sintel", "path": "/", "type": "directory", "size": len(FileBytes)}
	default:
		// As rest-api: only a 40-hex id or a file index is looked up, any
		// other content id (a file name, say) is a 400, not a 404.
		if !contentIDRe.MatchString(cid) {
			s.fail(w, 400, "bad_request", "failed to parse content id "+cid)
			return
		}
		s.fail(w, 404, "not_found", "content not found")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"source": src, "exports": exports})
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	body := []byte(FileBytes)
	if rng := r.Header.Get("Range"); rng != "" {
		var start int
		_, _ = fmt.Sscanf(rng, "bytes=%d-", &start)
		w.Header().Set("Content-Range",
			fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		w.WriteHeader(206)
		body = body[start:]
	}
	_, _ = w.Write(body)
}

func (s *Server) device(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/device/code":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code": "6c0b8bad-4b41-4bcb-9d10-4c0a0a8e1e3f", "user_code": "F7KQ-29XD",
			"verification_uri":          "http://" + r.Host + "/device",
			"verification_uri_complete": "http://" + r.Host + "/device?code=F7KQ-29XD",
			"expires_in":                600, "interval": 0,
		})
	case "/device/token":
		s.mu.Lock()
		s.polls++
		done := s.polls > s.ConfirmAfter
		s.mu.Unlock()
		if !done {
			s.fail(w, 400, "authorization_pending", "waiting for confirmation")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"key": ValidKey})
	}
}

// libEntry is a resource the fake store knows, for the library: what the
// server says of it once it is in the library.
type libEntry struct{ id, name, source, media string }

// catalog is every resource POST /library accepts, in listing order.
var catalog = []libEntry{
	{SintelID, "Sintel", "torrent", "movie"},
	{ClipID, "clip.mp4", "link", "clip"},
}

// collection is one of the account's collections; items are resource ids in
// the order they were put in.
type collection struct {
	ID, Name string
	Items    []string
}

func (s *Server) entry(id string) (libEntry, bool) {
	for _, e := range catalog {
		if e.id == id {
			return e, true
		}
	}
	return libEntry{}, false
}

// item is a library entry on the wire; a Legacy server knows no source,
// media or collections.
func (s *Server) item(e libEntry) map[string]any {
	it := map[string]any{"resource_id": e.id, "name": e.name,
		"size": 734003200, "files_count": 2, "added_at": "2026-01-02T15:04:05Z"}
	if !s.Legacy {
		in := []string{}
		for _, c := range s.sortedCollections() {
			if slices.Contains(c.Items, e.id) {
				in = append(in, c.ID)
			}
		}
		it["source"], it["media"], it["collections"] = e.source, e.media, in
	}
	return it
}

// typeMatches is the server's type filter: source for all, torrents,
// uploads, links; media for movies, series, clips, other.
func typeMatches(typ string, e libEntry) (match, known bool) {
	switch typ {
	case "all":
		return true, true
	case "torrents", "uploads", "links":
		return e.source+"s" == typ, true
	case "movies", "series", "clips", "other":
		section := map[string]string{"movie": "movies", "series": "series", "clip": "clips"}[e.media]
		if section == "" {
			section = "other" // an unknown media is other
		}
		return section == typ, true
	}
	return false, false
}

func (s *Server) libraryHandler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == "GET" && r.URL.Path == "/library" {
		s.libraryList(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/library" {
		var req struct {
			ResourceID string `json:"resource_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		e, ok := s.entry(req.ResourceID)
		switch {
		case !ok:
			s.fail(w, 404, "not_found", "resource not found")
		case s.library[e.id]:
			_ = json.NewEncoder(w).Encode(s.item(e)) // 200: idempotent re-add
		default:
			s.library[e.id] = true
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(s.item(e))
		}
		return
	}
	e, ok := s.entry(strings.TrimPrefix(r.URL.Path, "/library/"))
	switch {
	case !ok:
		s.fail(w, 404, "not_found", "resource not found")
	case r.Method == "DELETE":
		if !s.library[e.id] {
			s.fail(w, 404, "not_found", "not in library")
			return
		}
		delete(s.library, e.id)
		// the server's FK cascades: out of the library, out of every collection
		for _, c := range s.collections {
			c.Items = slices.DeleteFunc(c.Items, func(id string) bool { return id == e.id })
		}
		w.WriteHeader(204)
	case r.Method == "PATCH":
		var req struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		item := s.item(e)
		item["name"] = req.Name
		_ = json.NewEncoder(w).Encode(item)
	case r.Method == "GET":
		if !s.library[e.id] {
			s.fail(w, 404, "not_found", "not in library")
			return
		}
		_ = json.NewEncoder(w).Encode(s.item(e))
	default:
		s.fail(w, 404, "not_found", "resource not found")
	}
}

// libraryList is GET /library with type and collection; a Legacy server
// takes only the three old types and ignores collection.
func (s *Server) libraryList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	typ := q.Get("type")
	if typ == "" {
		typ = "all"
	}
	_, known := typeMatches(typ, libEntry{})
	if s.Legacy && typ != "all" && typ != "movies" && typ != "series" {
		known = false
	}
	if !known {
		s.fail(w, 400, "bad_request", "type must be all, torrents, uploads, links, movies, series, clips or other")
		return
	}
	resp := map[string]any{"limit": 100, "offset": 0, "type": typ, "sort": "recent"}
	var in *collection
	if colID, filtered := q["collection"]; filtered && !s.Legacy {
		if in = s.collection(colID[0]); in == nil {
			s.fail(w, 404, "not_found", "no such collection")
			return
		}
		resp["collection"] = in.ID
	}
	items := []any{}
	for _, e := range catalog {
		if match, _ := typeMatches(typ, e); match && s.library[e.id] && (in == nil || slices.Contains(in.Items, e.id)) {
			items = append(items, s.item(e))
		}
	}
	resp["items"], resp["items_count"] = items, len(items)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) collection(id string) *collection {
	for _, c := range s.collections {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// sortedCollections is the account's collections by name regardless of
// case, as the server lists them.
func (s *Server) sortedCollections() []*collection {
	out := slices.Clone(s.collections)
	slices.SortFunc(out, func(a, b *collection) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

func (s *Server) writeCollection(w http.ResponseWriter, status int, c *collection) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": c.ID, "name": c.Name,
		"items_count": len(c.Items), "created_at": "2026-12-12T10:00:00Z"})
}

// collectionsHandler is the collections surface with the real server's
// answers: POST is idempotent by name in any case (201 new, 200 existing,
// unchanged); items need to be in the library and come 1–1000 at a time;
// taking out an item that is not in the collection is a 404.
func (s *Server) collectionsHandler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/collections"), "/")
	var body struct {
		Name        string   `json:"name"`
		ResourceIDs []string `json:"resource_ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	name := strings.TrimSpace(body.Name)
	if len(parts) == 1 { // /collections
		switch r.Method {
		case "GET":
			items := []any{}
			for _, c := range s.sortedCollections() {
				items = append(items, map[string]any{"id": c.ID, "name": c.Name,
					"items_count": len(c.Items), "created_at": "2026-12-12T10:00:00Z"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "items_count": len(items)})
		case "POST":
			if name == "" {
				s.fail(w, 400, "bad_request", "collection name is empty")
				return
			}
			for _, c := range s.collections {
				if strings.EqualFold(c.Name, name) {
					s.writeCollection(w, 200, c)
					return
				}
			}
			c := &collection{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", len(s.collections)+1), Name: name}
			s.collections = append(s.collections, c)
			s.writeCollection(w, 201, c)
		default:
			s.fail(w, 404, "not_found", "resource not found")
		}
		return
	}
	c := s.collection(parts[1])
	if c == nil {
		s.fail(w, 404, "not_found", "no such collection")
		return
	}
	switch {
	case len(parts) == 2 && r.Method == "PATCH":
		if name == "" {
			s.fail(w, 400, "bad_request", "collection name is empty")
			return
		}
		for _, o := range s.collections {
			if o != c && strings.EqualFold(o.Name, name) {
				s.fail(w, 409, "conflict", "another collection has this name")
				return
			}
		}
		c.Name = name
		s.writeCollection(w, 200, c)
	case len(parts) == 2 && r.Method == "DELETE":
		s.collections = slices.DeleteFunc(s.collections, func(o *collection) bool { return o == c })
		w.WriteHeader(204)
	case len(parts) == 3 && parts[2] == "items" && r.Method == "POST":
		if n := len(body.ResourceIDs); n == 0 || n > 1000 {
			s.fail(w, 400, "bad_request", "resource_ids must hold 1 to 1000 ids")
			return
		}
		// every id is checked before any goes in: a 400 changes nothing
		for i, id := range body.ResourceIDs {
			if !hexIDRe.MatchString(strings.ToLower(id)) {
				s.fail(w, 400, "bad_request", fmt.Sprintf("resource_ids[%d] is not a resource id", i))
				return
			}
		}
		added, notIn := 0, []string{}
		for _, id := range body.ResourceIDs {
			id = strings.ToLower(id)
			switch {
			case !s.library[id]:
				if !slices.Contains(notIn, id) {
					notIn = append(notIn, id)
				}
			case !slices.Contains(c.Items, id):
				c.Items = append(c.Items, id)
				added++
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"added": added, "items_count": len(c.Items), "not_in_library": notIn})
	case len(parts) == 4 && parts[2] == "items" && r.Method == "DELETE":
		i := slices.Index(c.Items, strings.ToLower(parts[3]))
		if i < 0 {
			s.fail(w, 404, "not_found", "no such item in this collection")
			return
		}
		c.Items = slices.Delete(c.Items, i, i+1)
		w.WriteHeader(204)
	default:
		s.fail(w, 404, "not_found", "resource not found")
	}
}

func (s *Server) vault(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pledge := map[string]any{"pledge_id": "3fa85f64-5717-4562-b3fc-2c963f66afa6",
		"resource_id": SintelID, "name": "Sintel", "amount": 1, "frozen": false,
		"funded": true, "vaulted": false, "expired": false, "required_vp": 1,
		"funded_vp": 1, "created_at": "2026-01-02T15:04:05Z"}
	switch {
	case r.Method == "GET" && r.URL.Path == "/vault":
		total, avail := 100.0, 99.0
		_ = json.NewEncoder(w).Encode(map[string]any{
			"points":  map[string]any{"total": total, "available": avail, "funded": 1, "frozen": 0, "claimable": 1},
			"content": map[string]any{"vaulted": 0, "loading": 1, "expiring": 0},
			"pledges": []any{pledge},
		})
	case r.Method == "POST" && r.URL.Path == "/vault/pledges":
		if _, ok := s.pledged[SintelID]; ok {
			s.fail(w, 409, "conflict", "pledge already exists")
			return
		}
		s.pledged[SintelID] = 0
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(pledge)
	case r.Method == "GET" && r.URL.Path == "/vault/pledges/"+SintelID:
		n := s.pledged[SintelID]
		s.pledged[SintelID] = n + 1
		st := map[string]any{}
		for k, v := range pledge {
			st[k] = v
		}
		switch {
		case n == 0:
			st["status"] = "storing"
			st["progress"] = 50.0
			st["stored_size"] = 367001600
			st["total_size"] = 734003200
		default:
			st["status"] = "vaulted"
			st["vaulted"] = true
		}
		_ = json.NewEncoder(w).Encode(st)
	case r.Method == "DELETE" && r.URL.Path == "/vault/pledges/"+SintelID:
		delete(s.pledged, SintelID)
		w.WriteHeader(204)
	default:
		s.fail(w, 404, "not_found", "resource not found")
	}
}
