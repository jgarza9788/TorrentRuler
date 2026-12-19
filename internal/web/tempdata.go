package web

import (
	"encoding/base64"
	"sort"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

const (
	tempDataCookie  = ".AspNetCore.Mvc.CookieTempDataProvider"
	tempDataPurpose = "Microsoft.AspNetCore.Mvc.CookieTempDataProviderToken.v1"
)

// tdEntry is one TempData value: a string, or (for cookies written with other types) raw JSON.
type tdEntry struct {
	key   string
	str   *string        // nil: not a string (null, number, bool, array, object)
	elem  *jsonx.Element // the value when str is nil
	order int
}

// TempData is TempDataDictionary over CookieTempDataProvider. Keys compare OrdinalIgnoreCase.
type TempData struct {
	x        *Ctx
	loaded   bool
	data     map[string]*tdEntry // key: upper-cased
	initial  map[string]bool     // unread keys (kept on save)
	retained map[string]bool
	next     int
}

func (x *Ctx) tempData() *TempData {
	if x.td == nil {
		x.td = &TempData{x: x}
		// SaveTempDataFilter: saved when the result executes (before the response starts).
		x.onStart(func() {
			if !x.tdUnhandled {
				x.td.save()
			}
		})
	}
	return x.td
}

func (t *TempData) load() {
	if t.loaded {
		return
	}
	t.loaded = true
	t.data = map[string]*tdEntry{}
	t.retained = map[string]bool{}
	for _, e := range t.x.loadTempDataCookie() {
		e.order = t.next
		t.next++
		t.data[upperInv(e.key)] = e
	}
	t.initial = map[string]bool{}
	for k := range t.data {
		t.initial[k] = true
	}
}

// Peek reads a value without marking it for deletion.
func (t *TempData) Peek(key string) (string, bool) {
	t.load()
	e, ok := t.data[upperInv(key)]
	if !ok || e.str == nil {
		return "", false
	}
	return *e.str, true
}

// Get is the indexer getter: the key is marked read (deleted at save unless kept).
func (t *TempData) Get(key string) (string, bool) {
	t.load()
	k := upperInv(key)
	e, ok := t.data[k]
	if !ok {
		return "", false
	}
	delete(t.initial, k)
	if e.str == nil {
		return "", false
	}
	return *e.str, true
}

// Set is the indexer setter.
func (t *TempData) Set(key, value string) {
	t.load()
	k := upperInv(key)
	v := value
	if e, ok := t.data[k]; ok {
		e.str = &v
		e.elem = nil
	} else {
		t.data[k] = &tdEntry{key: key, str: &v, order: t.next}
		t.next++
	}
	t.initial[k] = true
}

// Remove deletes a key.
func (t *TempData) Remove(key string) {
	t.load()
	k := upperInv(key)
	delete(t.initial, k)
	delete(t.data, k)
}

func (t *TempData) save() {
	if !t.loaded {
		return
	}
	for k := range t.data {
		if !t.initial[k] && !t.retained[k] {
			delete(t.data, k)
		}
	}
	entries := make([]*tdEntry, 0, len(t.data))
	for _, e := range t.data {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	t.x.saveTempDataCookie(entries)
}

func (x *Ctx) tempDataCookieOptions() cookieOptions {
	return cookieOptions{path: "/", secure: x.R.TLS != nil, sameSite: sameSiteLax, httpOnly: true}
}

// loadTempDataCookie is CookieTempDataProvider.LoadTempData.
func (x *Ctx) loadTempDataCookie() []*tdEntry {
	if _, ok := x.cookies.get(tempDataCookie); !ok {
		return nil
	}
	v, _ := x.getChunkedCookie(tempDataCookie)
	if v == "" {
		return nil
	}
	entries, err := x.S.unprotectTempData(v)
	if err != nil {
		tdLog.Warn(err, "The temp data cookie {CookieName} could not be loaded.", tempDataCookie)
		if !x.started {
			x.deleteChunkedCookie(tempDataCookie, x.tempDataCookieOptions())
		}
		return nil
	}
	return entries
}

func (s *Server) unprotectTempData(v string) ([]*tdEntry, error) {
	b, err := dotnet.Base64UrlDecode(v)
	if err != nil {
		return nil, err
	}
	plain, err := s.tdProtector.UnprotectBytes(b)
	if err != nil {
		return nil, err
	}
	if len(plain) == 0 {
		return nil, nil
	}
	doc, err := jsonx.ParseElement(plain)
	if err != nil {
		return nil, err
	}
	if doc.Kind != jsonx.KindObject {
		return nil, dotnet.InvalidOperation("The requested operation requires an element of type 'Object'.")
	}
	var out []*tdEntry
	seen := map[string]int{}
	for _, m := range doc.Members {
		e := &tdEntry{key: m.Name}
		if m.Value.Kind == jsonx.KindString {
			str := m.Value.Str
			e.str = &str
		} else {
			e.elem = m.Value
		}
		if i, ok := seen[m.Name]; ok { // the dictionary indexer: a later duplicate wins
			out[i] = e
			continue
		}
		seen[m.Name] = len(out)
		out = append(out, e)
	}
	return out, nil
}

// saveTempDataCookie is CookieTempDataProvider.SaveTempData.
func (x *Ctx) saveTempDataCookie(entries []*tdEntry) {
	o := x.tempDataCookieOptions()
	if len(entries) == 0 {
		x.deleteChunkedCookie(tempDataCookie, o)
		return
	}
	w := jsonx.NewWriter(false)
	w.StartObject()
	for _, e := range entries {
		w.Key(e.key)
		if e.str != nil {
			w.Str(*e.str)
		} else {
			w.Element(e.elem)
		}
	}
	w.EndObject()
	b, err := x.S.tdProtector.ProtectBytes([]byte(w.String()))
	if err != nil {
		panic(err)
	}
	x.appendChunkedCookie(tempDataCookie, base64.RawURLEncoding.EncodeToString(b), o)
}
