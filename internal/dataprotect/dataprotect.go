// Package dataprotect is a compatible port of ASP.NET Core Data Protection as the application
// configured it: SetApplicationName("torrentruler"), PersistKeysToFileSystem(dir), default
// algorithms (AES-256-CBC + HMACSHA256, managed implementation), no key encryption at rest.
// Payloads and key files interoperate with the .NET implementation in both directions.
package dataprotect

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	mrand "math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
)

const (
	magicHeader          = 0x09F0C9F0
	keyPropagationWindow = 48 * time.Hour
	keyRingRefreshPeriod = 24 * time.Hour
	maxServerClockSkew   = 5 * time.Minute
	newKeyLifetime       = 90 * 24 * time.Hour
	maxDecryptRetries    = 10
	decryptRetryDelay    = 200 * time.Millisecond
	deserializerType     = "Microsoft.AspNetCore.DataProtection.AuthenticatedEncryption.ConfigurationModel.AuthenticatedEncryptorDescriptorDeserializer, Microsoft.AspNetCore.DataProtection, Version=9.0.0.0, Culture=neutral, PublicKeyToken=adb9793829ddae60"
	dpWarn               = " For more information go to https://aka.ms/aspnet/dataprotectionwarning"
)

func cryptoErr(msg string, inner error) error {
	return &dotnet.Exception{Type: "CryptographicException", Message: msg, Inner: inner}
}

func genericErr(inner error) error {
	return cryptoErr("An error occurred during a cryptographic operation. Refer to the inner exception for more information.", inner)
}

// ---- GUIDs in .NET byte order ----

type guid [16]byte // Guid.ToByteArray() layout

func (g guid) String() string { // "D" format
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", binary.LittleEndian.Uint32(g[0:4]), binary.LittleEndian.Uint16(g[4:6]),
		binary.LittleEndian.Uint16(g[6:8]), g[8:10], g[10:16])
}

// parseGUID is new Guid(string) for the N, D, B and P formats.
func parseGUID(s string) (guid, bool) {
	s = strings.TrimSpace(s)
	switch {
	case len(s) == 32 && !strings.Contains(s, "-"):
		s = s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
	case len(s) == 38 && (s[0] == '{' && s[37] == '}' || s[0] == '(' && s[37] == ')'):
		s = s[1:37]
	}
	parts := strings.Split(s, "-")
	if len(parts) != 5 || len(parts[0]) != 8 || len(parts[1]) != 4 || len(parts[2]) != 4 || len(parts[3]) != 4 || len(parts[4]) != 12 {
		return guid{}, false
	}
	var raw [16]byte
	hexb := func(h string) ([]byte, bool) {
		b := make([]byte, len(h)/2)
		for i := range b {
			var v byte
			for j := 0; j < 2; j++ {
				c := h[2*i+j]
				switch {
				case c >= '0' && c <= '9':
					v = v<<4 | (c - '0')
				case c >= 'a' && c <= 'f':
					v = v<<4 | (c - 'a' + 10)
				case c >= 'A' && c <= 'F':
					v = v<<4 | (c - 'A' + 10)
				default:
					return nil, false
				}
			}
			b[i] = v
		}
		return b, true
	}
	p0, ok0 := hexb(parts[0])
	p1, ok1 := hexb(parts[1])
	p2, ok2 := hexb(parts[2])
	p3, ok3 := hexb(parts[3])
	p4, ok4 := hexb(parts[4])
	if !(ok0 && ok1 && ok2 && ok3 && ok4) {
		return guid{}, false
	}
	raw[0], raw[1], raw[2], raw[3] = p0[3], p0[2], p0[1], p0[0]
	raw[4], raw[5] = p1[1], p1[0]
	raw[6], raw[7] = p2[1], p2[0]
	copy(raw[8:10], p3)
	copy(raw[10:16], p4)
	return raw, true
}

func newGUID() guid {
	var g guid
	rand.Read(g[:])
	g[7] = g[7]&0x0F | 0x40 // version 4 (byte 7 holds the high byte of the third group)
	g[8] = g[8]&0x3F | 0x80
	return g
}

// ---- keys ----

type key struct {
	id         guid
	creation   time.Time
	activation time.Time
	expiration time.Time
	masterKey  []byte
	revoked    bool
	enc        *encryptor

	// Descriptor failure (Key._descriptorException semantics): descErr is what deserializing the
	// descriptor raises; descCached marks it as cached, so it is rethrown without being logged.
	descErr    error
	descCached bool
	element    string // the key element without child nodes, for logs
}

func (k *key) isExpired(now time.Time) bool { return !k.expiration.After(now) }

type xmlKey struct {
	XMLName    xml.Name `xml:"key"`
	ID         *string  `xml:"id,attr"`
	Creation   *string  `xml:"creationDate"`
	Activation *string  `xml:"activationDate"`
	Expiration *string  `xml:"expirationDate"`
	Descriptor *struct {
		Type  string `xml:"deserializerType,attr"`
		Inner *struct {
			Encryption *struct {
				Algorithm string `xml:"algorithm,attr"`
			} `xml:"encryption"`
			Validation *struct {
				Algorithm string `xml:"algorithm,attr"`
			} `xml:"validation"`
			MasterKey *struct {
				Value *string `xml:"value"`
			} `xml:"masterKey"`
		} `xml:"descriptor"`
	} `xml:"descriptor"`
}

type xmlRevocation struct {
	XMLName xml.Name `xml:"revocation"`
	Date    *string  `xml:"revocationDate"`
	Key     *struct {
		ID *string `xml:"id,attr"`
	} `xml:"key"`
}

var xsdDateRe = regexp.MustCompile(`^(-?\d{4,})-(\d{2})-(\d{2})(?:T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?)?(Z|[+-]\d{2}:\d{2})?$`)

// parseXMLDate is XmlConvert.ToDateTimeOffset (xsd:dateTime or xsd:date; no zone means local).
func parseXMLDate(s string) (time.Time, bool) {
	m := xsdDateRe.FindStringSubmatch(strings.Trim(s, " \t\r\n"))
	if m == nil {
		return time.Time{}, false
	}
	n := func(x string) int {
		v := 0
		for _, c := range x {
			v = v*10 + int(c-'0')
		}
		return v
	}
	y, mo, d := n(m[1]), n(m[2]), n(m[3])
	h, mi, sec := n(m[4]), n(m[5]), n(m[6])
	if y < 1 || y > 9999 || mo < 1 || mo > 12 || d < 1 || d > time.Date(y, time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day() || h > 23 || mi > 59 || sec > 59 {
		return time.Time{}, false
	}
	frac := 0
	if m[7] != "" {
		f := (m[7] + "0000000")[:7]
		frac = n(f) * 100
	}
	loc := time.Local
	switch {
	case m[8] == "Z":
		loc = time.UTC
	case m[8] != "":
		off := n(m[8][1:3])*3600 + n(m[8][4:6])*60
		if n(m[8][1:3]) > 14 || n(m[8][4:6]) > 59 {
			return time.Time{}, false
		}
		if m[8][0] == '-' {
			off = -off
		}
		loc = time.FixedZone("", off)
	}
	return time.Date(y, time.Month(mo), d, h, mi, sec, frac, loc), true
}

// formatXMLDate is XmlConvert.ToString(DateTimeOffset): yyyy-MM-ddTHH:mm:ss.FFFFFFF and "Z"
// for a zero offset.
func formatXMLDate(t time.Time) string {
	s := t.Format("2006-01-02T15:04:05")
	if ticks := t.Nanosecond() / 100; ticks != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%07d", ticks), "0")
	}
	_, off := t.Zone()
	if off == 0 {
		return s + "Z"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return s + fmt.Sprintf("%s%02d:%02d", sign, off/3600, (off%3600)/60)
}

// ---- provider ----

// Provider is the application's data-protection root, sharing the key ring directory.
type Provider struct {
	dir string
	log *logx.Logger

	ringLog     *logx.Logger
	resolverLog *logx.Logger
	known       map[guid]*key
	descMu      sync.Mutex

	mu          sync.Mutex
	ring        *keyRing
	refreshAt   time.Time
	task        *ringTask
	autoRefresh time.Time
}

// ringTask is the in-flight key-ring refresh (KeyRingProvider._cacheableKeyRingTask).
type ringTask struct {
	done chan struct{}
	ring *keyRing
	exp  time.Time
	err  error
}

func (t *ringTask) completed() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

type keyRing struct {
	defaultKey *key
	keys       map[guid]*key
}

// New opens (lazily) the key ring in dir.
func New(dir string) *Provider {
	return &Provider{dir: dir, log: logx.Get("Microsoft.AspNetCore.DataProtection.KeyManagement.XmlKeyManager"),
		ringLog:     logx.Get("Microsoft.AspNetCore.DataProtection.KeyManagement.KeyRingProvider"),
		resolverLog: logx.Get("Microsoft.AspNetCore.DataProtection.KeyManagement.DefaultKeyResolver"),
		known:       map[guid]*key{},
		autoRefresh: time.Now().UTC().Add(2 * time.Minute)}
}

// loadKeys is FileSystemXmlRepository.GetAllElements + XmlKeyManager.GetAllKeys: every "*.xml"
// entry (case-sensitive, unsorted directory order) must parse; malformed key elements are
// logged and skipped, malformed revocations and duplicate key ids fail the whole read. Keys seen
// before are cloned from the first instance read (XmlKeyManager._knownKeyMap).
func (p *Provider) loadKeys() ([]*key, error) {
	if err := dotnet.CreateDirectory(p.dir); err != nil {
		return nil, err
	}
	d, err := os.Open(p.dir)
	if err != nil {
		return nil, dotnet.IOError(err, p.dir, true)
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return nil, dotnet.IOError(err, p.dir, true)
	}
	var keys []*key
	byID := map[guid]*key{}
	var revokedIDs []guid
	revokedSeen := map[guid]bool{}
	var massRevocation *time.Time
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".xml") {
			continue
		}
		full := filepath.Join(p.dir, e.Name())
		if e.IsDir() {
			return nil, dotnet.IOError(syscall.EACCES, full, false)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, dotnet.IOError(err, full, false)
		}
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		root, err := rootElement(data)
		if err != nil {
			return nil, dotnet.NewException("XmlException", xmlErrMsg(err))
		}
		name := root.Name.Local
		if root.Name.Space != "" {
			name = "{" + root.Name.Space + "}" + name
		}
		switch name {
		case "key":
			k := p.processKeyElement(data, root)
			if k == nil {
				continue
			}
			if _, dup := byID[k.id]; dup {
				return nil, dotnet.NewException("InvalidOperationException", "The key "+braced(k.id)+" already exists in the keyring."+dpWarn)
			}
			byID[k.id] = k
			keys = append(keys, k)
		case "revocation":
			var xr xmlRevocation
			if err := xml.Unmarshal(data, &xr); err != nil {
				return nil, dotnet.NewException("XmlException", xmlErrMsg(err))
			}
			var rerr error
			switch {
			case xr.Key == nil:
				rerr = dotnet.NullReference()
			case xr.Key.ID != nil && *xr.Key.ID == "*":
				if xr.Date == nil {
					rerr = dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'element')")
				} else if d, ok := parseXMLDate(*xr.Date); !ok {
					rerr = dotnet.NewException("FormatException", "The string '"+*xr.Date+"' is not a valid AllXsd value.")
				} else if massRevocation == nil || d.After(*massRevocation) {
					massRevocation = &d
				}
			case xr.Key.ID == nil:
				rerr = dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'g')")
			default:
				id, ok := parseGUID(*xr.Key.ID)
				if !ok {
					rerr = dotnet.NewException("FormatException", "Unrecognized Guid format.")
				} else if !revokedSeen[id] {
					revokedSeen[id] = true
					revokedIDs = append(revokedIDs, id)
				}
			}
			if rerr != nil {
				p.log.Error(rerr, "An exception occurred while processing the revocation element '{RevocationElement}'. Cannot continue keyring processing.", elementText(data))
				return nil, rerr
			}
		default:
			p.log.Warn(nil, "Unknown element with name '{Name}' found in keyring, skipping.", name)
		}
	}
	for _, id := range revokedIDs {
		if k, ok := byID[id]; ok {
			k.revoked = true
		} else {
			p.log.Warn(nil, "Tried to process revocation of key {KeyId:B}, but no such key was found in keyring. Skipping.", braced(id))
		}
	}
	if massRevocation != nil {
		for _, k := range keys {
			if k.creation.Before(*massRevocation) {
				k.revoked = true
			}
		}
	}
	return keys, nil
}

// rootElement returns the document's root start tag.
func rootElement(data []byte) (xml.StartElement, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		if cd, ok := tok.(xml.CharData); ok {
			if t := strings.TrimLeft(string(cd), " \t\r\n"); t != "" {
				line, col := dec.InputPos()
				// position of the first non-whitespace character of this text run
				consumed := string(cd)
				pre := consumed[:len(consumed)-len(t)]
				line, col = line-strings.Count(consumed, "\n"), 0
				_ = col
				if i := strings.LastIndex(pre, "\n"); i >= 0 {
					line += strings.Count(pre, "\n")
					col = len(pre) - i
				} else {
					col = len(pre) + 1
				}
				return xml.StartElement{}, &rootTextError{line: line, col: col}
			}
		}
		if se, ok := tok.(xml.StartElement); ok {
			// the rest must be well-formed too
			if err := dec.Skip(); err != nil {
				return xml.StartElement{}, err
			}
			for {
				if _, err := dec.Token(); err != nil {
					if err == io.EOF {
						return se, nil
					}
					return xml.StartElement{}, err
				}
			}
		}
	}
}

// elementText is XElement.ToString() of the file's root element.
func elementText(data []byte) string {
	if n := parseXElement(data); n != nil {
		return n.String()
	}
	return ""
}

// withoutChildNodes is XElement.WithoutChildNodes().ToString() for the file's root element.
func withoutChildNodes(data []byte) string {
	n := parseXElement(data)
	if n == nil {
		return ""
	}
	return (&xnode{name: n.name, attrs: n.attrs}).String()
}

// processKeyElement is XmlKeyManager.ProcessKeyElement (nil when the element is unusable).
func (p *Provider) processKeyElement(data []byte, root xml.StartElement) *key {
	elem := withoutChildNodes(data)
	var xk xmlKey
	fail := func(err error) *key {
		p.log.Error(err, "An exception occurred while processing the key element '{Element}'.", elem)
		return nil
	}
	if err := xml.Unmarshal(data, &xk); err != nil {
		return fail(dotnet.NewException("XmlException", xmlErrMsg(err)))
	}
	if xk.ID == nil {
		return fail(dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'attribute')"))
	}
	id, ok := parseGUID(*xk.ID)
	if !ok {
		return fail(dotnet.NewException("FormatException", "Unrecognized Guid format."))
	}
	if known, ok := p.known[id]; ok {
		c := *known
		c.revoked = false
		return &c
	}
	var dates [3]time.Time
	for i, v := range []*string{xk.Creation, xk.Activation, xk.Expiration} {
		if v == nil {
			return fail(dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'element')"))
		}
		t, ok := parseXMLDate(*v)
		if !ok {
			return fail(dotnet.NewException("FormatException", "The string '"+*v+"' is not a valid AllXsd value."))
		}
		dates[i] = t
	}
	k := &key{id: id, creation: dates[0], activation: dates[1], expiration: dates[2], element: elem}
	desc := xk.Descriptor
	switch {
	case desc == nil:
		k.descErr = dotnet.NullReference()
	case !strings.HasPrefix(desc.Type, "Microsoft.AspNetCore.DataProtection.AuthenticatedEncryption.ConfigurationModel.AuthenticatedEncryptorDescriptorDeserializer"):
		k.descErr = typeLoadError(desc.Type)
	case desc.Inner == nil || desc.Inner.Encryption == nil || desc.Inner.Validation == nil || desc.Inner.MasterKey == nil || desc.Inner.MasterKey.Value == nil:
		k.descErr = dotnet.NullReference()
	case desc.Inner.Encryption.Algorithm != "AES_256_CBC":
		k.descErr = dotnet.NewException("ArgumentException", "Requested value '"+desc.Inner.Encryption.Algorithm+"' was not found.")
	case desc.Inner.Validation.Algorithm != "HMACSHA256":
		k.descErr = dotnet.NewException("ArgumentException", "Requested value '"+desc.Inner.Validation.Algorithm+"' was not found.")
	default:
		mk, err := dotnet.FromBase64String(*desc.Inner.MasterKey.Value)
		if err != nil {
			k.descErr = err
		} else {
			k.masterKey = mk
			k.enc = newEncryptor(mk)
		}
	}
	p.known[id] = k
	return k
}

// descriptor is Key.Descriptor: a failure is logged when first raised and cached until reset.
func (p *Provider) descriptor(k *key) error {
	if k.descErr == nil {
		return nil
	}
	p.descMu.Lock()
	defer p.descMu.Unlock()
	if !k.descCached {
		p.log.Error(k.descErr, "An exception occurred while processing the key element '{Element}'.", k.element)
		k.descCached = true
	}
	return k.descErr
}

// canCreateEncryptor is DefaultKeyResolver.CanCreateAuthenticatedEncryptor, retries shared
// across one resolution.
func (p *Provider) canCreateEncryptor(k *key, retries *int) bool {
	var errs []error
	for {
		err := p.descriptor(k)
		if err == nil {
			return true
		}
		if *retries > 0 {
			if errs == nil {
				errs = []error{}
			} else {
				*retries--
			}
			errs = append(errs, err)
		}
		if *retries <= 0 {
			logged := err
			if errs != nil {
				msg := "One or more errors occurred."
				for _, e := range errs {
					msg += " (" + e.Error() + ")"
				}
				logged = dotnet.NewException("AggregateException", msg)
			}
			p.resolverLog.Warn(logged, "Key {KeyId:B} is ineligible to be the default key because its {MethodName} method failed after the maximum number of retries.", braced(k.id), "CreateEncryptor")
			return false
		}
		p.resolverLog.Debug("Key {KeyId:B} method {MethodName} failed. Retrying.", braced(k.id), "CreateEncryptor")
		p.descMu.Lock()
		k.descCached = false
		p.descMu.Unlock()
		time.Sleep(decryptRetryDelay)
	}
}

type rootTextError struct{ line, col int }

func (e *rootTextError) Error() string {
	return fmt.Sprintf("Data at the root level is invalid. Line %d, position %d.", e.line, e.col)
}

// xmlErrMsg approximates System.Xml's message for an unreadable key-ring file.
func xmlErrMsg(err error) string {
	if rt, ok := err.(*rootTextError); ok {
		return rt.Error()
	}
	if se, ok := err.(*xml.SyntaxError); ok {
		return fmt.Sprintf("Data at the root level is invalid. Line %d, position 1.", se.Line)
	}
	return "Root element is missing."
}

// findDefaultKey is DefaultKeyResolver.FindDefaultKey.
func (p *Provider) findDefaultKey(now time.Time, keys []*key) (def, fallback *key) {
	var preferred *key
	cands := []*key{}
	for _, k := range keys {
		if !k.activation.After(now.Add(maxServerClockSkew)) {
			cands = append(cands, k)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if !cands[i].activation.Equal(cands[j].activation) {
			return cands[i].activation.After(cands[j].activation)
		}
		return guidLess(cands[i].id, cands[j].id)
	})
	retries := maxDecryptRetries
	if len(cands) > 0 {
		preferred = cands[0]
		if !preferred.revoked && !preferred.isExpired(now) && p.canCreateEncryptor(preferred, &retries) {
			return preferred, nil
		}
	}
	var older, newer []*key
	for _, k := range keys {
		if k.revoked {
			continue
		}
		if k != preferred && !k.creation.After(now.Add(-keyPropagationWindow)) {
			older = append(older, k)
		}
		if k.creation.After(now.Add(-keyPropagationWindow)) {
			newer = append(newer, k)
		}
	}
	sort.SliceStable(older, func(i, j int) bool { return older[i].creation.After(older[j].creation) })
	sort.SliceStable(newer, func(i, j int) bool { return newer[i].creation.Before(newer[j].creation) })
	for _, k := range append(older, newer...) {
		if p.canCreateEncryptor(k, &retries) {
			return nil, k
		}
	}
	return nil, nil
}

// guidLess orders like System.Guid.CompareTo (fields compared as unsigned integers).
func guidLess(a, b guid) bool {
	a1, b1 := binary.LittleEndian.Uint32(a[0:4]), binary.LittleEndian.Uint32(b[0:4])
	if a1 != b1 {
		return a1 < b1
	}
	a2, b2 := binary.LittleEndian.Uint16(a[4:6]), binary.LittleEndian.Uint16(b[4:6])
	if a2 != b2 {
		return a2 < b2
	}
	a3, b3 := binary.LittleEndian.Uint16(a[6:8]), binary.LittleEndian.Uint16(b[6:8])
	if a3 != b3 {
		return a3 < b3
	}
	return bytes.Compare(a[8:], b[8:]) < 0
}

// buildRing is KeyRingProvider.CreateCacheableKeyRingCore.
func (p *Provider) buildRing(now time.Time) (*keyRing, time.Time, error) {
	var justAdded *key
	for attempt := 0; attempt < 3; attempt++ {
		keys, err := p.loadKeys()
		if err != nil {
			return nil, time.Time{}, err
		}
		def, fallback := p.findDefaultKey(now, keys)
		var chosen *key
		if justAdded != nil {
			chosen = def
			if chosen == nil {
				chosen = fallback
			}
			if chosen == nil {
				chosen = justAdded
			}
		} else {
			generate := def == nil
			if !generate {
				horizon := now.Add(keyRingRefreshPeriod + keyPropagationWindow)
				if def.expiration.Before(horizon) {
					next, _ := p.findDefaultKey(def.expiration, keys)
					generate = next == nil || next.expiration.Before(horizon)
				}
			}
			if generate {
				var err error
				if def == nil {
					justAdded, err = p.createKey(now, now, now.Add(newKeyLifetime))
				} else {
					justAdded, err = p.createKey(now, def.expiration, now.Add(newKeyLifetime))
				}
				if err != nil {
					return nil, time.Time{}, err
				}
				continue
			}
			chosen = def
		}
		if chosen.revoked {
			return nil, time.Time{}, dotnet.NewException("InvalidOperationException", "The key ring's default data protection key "+braced(chosen.id)+" has been revoked.")
		}
		ring := &keyRing{defaultKey: chosen, keys: map[guid]*key{}}
		for _, k := range keys {
			ring.keys[k.id] = k
		}
		if justAdded != nil {
			if _, ok := ring.keys[justAdded.id]; !ok {
				ring.keys[justAdded.id] = justAdded
			}
		}
		period := keyRingRefreshPeriod - time.Duration(float64(keyRingRefreshPeriod)*mrand.Float64()*0.2)
		exp := now.Add(period)
		if chosen.expiration.After(now) && chosen.expiration.Before(exp) {
			exp = chosen.expiration
		}
		return ring, exp, nil
	}
	return nil, time.Time{}, dotnet.NewException("InvalidOperationException", "The key ring does not contain a valid default protection key.")
}

func braced(g guid) string { return "{" + g.String() + "}" }

// createKey is XmlKeyManager.CreateNewKey + FileSystemXmlRepository.StoreElement.
func (p *Provider) createKey(now, activation, expiration time.Time) (*key, error) {
	id := newGUID()
	creation := now
	if activation.Before(now) {
		creation = activation
	}
	mk := make([]byte, 64)
	rand.Read(mk)
	creation, activation, expiration = creation.UTC(), activation.UTC(), expiration.UTC()
	doc := "\uFEFF<?xml version=\"1.0\" encoding=\"utf-8\"?>\n" +
		"<key id=\"" + id.String() + "\" version=\"1\">\n" +
		"  <creationDate>" + formatXMLDate(creation) + "</creationDate>\n" +
		"  <activationDate>" + formatXMLDate(activation) + "</activationDate>\n" +
		"  <expirationDate>" + formatXMLDate(expiration) + "</expirationDate>\n" +
		"  <descriptor deserializerType=\"" + deserializerType + "\">\n" +
		"    <descriptor>\n" +
		"      <encryption algorithm=\"AES_256_CBC\" />\n" +
		"      <validation algorithm=\"HMACSHA256\" />\n" +
		"      <masterKey p4:requiresEncryption=\"true\" xmlns:p4=\"http://schemas.asp.net/2015/03/dataProtection\">\n" +
		"        <!-- Warning: the key below is in an unencrypted form. -->\n" +
		"        <value>" + base64.StdEncoding.EncodeToString(mk) + "</value>\n" +
		"      </masterKey>\n" +
		"    </descriptor>\n" +
		"  </descriptor>\n" +
		"</key>"
	p.log.Warn(nil, "No XML encryptor configured. Key {KeyId:B} may be persisted to storage in unencrypted form.", braced(id))
	if err := os.MkdirAll(p.dir, 0o777); err != nil {
		return nil, dotnet.IOError(err, p.dir, true)
	}
	tmp := filepath.Join(p.dir, newGUID().String()+".tmp")
	final := filepath.Join(p.dir, "key-"+id.String()+".xml")
	if err := os.WriteFile(tmp, []byte(doc), 0o600); err != nil {
		return nil, dotnet.IOError(err, tmp, false)
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return nil, dotnet.IOError(err, final, false)
	}
	return &key{id: id, creation: creation, activation: activation, expiration: expiration, masterKey: mk, enc: newEncryptor(mk)}, nil
}

// currentRing is KeyRingProvider.GetCurrentKeyRingCore (the .NET 9 asynchronous-refresh path):
// an expired ring keeps being served while a refresh runs; a failed refresh is reported to the
// caller that collects it, and an expired ring is then extended by two minutes.
func (p *Provider) currentRing(force bool) (*keyRing, error) {
	now := dotnet.UtcNow()
	p.mu.Lock()
	var stale *keyRing
	if !force {
		if p.ring != nil && now.Before(p.refreshAt) {
			r := p.ring
			p.mu.Unlock()
			return r, nil
		}
		stale = p.ring
	}
	t := p.task
	if t == nil {
		t = &ringTask{done: make(chan struct{})}
		p.task = t
		go func() {
			t.ring, t.exp, t.err = p.buildRing(now)
			close(t.done)
		}()
	}
	if t.completed() {
		r, err := p.fromTask(t, now)
		p.mu.Unlock()
		return r, err
	}
	p.mu.Unlock()
	if stale != nil {
		return stale, nil
	}
	<-t.done
	p.mu.Lock()
	defer p.mu.Unlock()
	r, err := p.fromTask(t, now)
	if err != nil {
		return nil, err
	}
	if r == nil {
		if p.ring == nil {
			return nil, &dotnet.Exception{Type: "InvalidOperationException",
				Message: "Another thread failed to refresh the key ring. Refer to the inner exception for more information.", Inner: t.err}
		}
		r = p.ring
	}
	return r, nil
}

// fromTask is GetKeyRingFromCompletedTaskUnsynchronized; p.mu is held.
func (p *Provider) fromTask(t *ringTask, now time.Time) (*keyRing, error) {
	if t != p.task {
		return nil, nil
	}
	p.task = nil
	if t.err != nil {
		if p.ring != nil && !now.Before(p.refreshAt) {
			p.refreshAt = now.Add(2 * time.Minute)
			p.ringLog.Error(t.err, "An error occurred while refreshing the key ring. Will try again in 2 minutes.")
		} else {
			p.ringLog.Error(t.err, "An error occurred while reading the key ring.")
		}
		return nil, t.err
	}
	p.ring, p.refreshAt = t.ring, t.exp
	return t.ring, nil
}

func isCrypto(err error) bool { return dotnet.TypeOf(err) == "CryptographicException" }

// EnsureKey creates the key ring (and a key, if needed) up front.
func (p *Provider) EnsureKey() error {
	_, err := p.currentRing(false)
	return err
}

// ---- protector ----

// Protector is IDataProtector for a purpose chain under the application discriminator.
type Protector struct {
	p   *Provider
	aad []byte // template; bytes 4..20 hold the key id
}

// CreateProtector is provider.CreateProtector(purpose) (the application name is the first purpose).
func (p *Provider) CreateProtector(purposes ...string) *Protector {
	all := append([]string{"torrentruler"}, purposes...)
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(magicHeader))
	b.Write(make([]byte, 16))
	binary.Write(&b, binary.BigEndian, uint32(len(all)))
	for _, s := range all {
		writeBinaryString(&b, s)
	}
	return &Protector{p: p, aad: b.Bytes()}
}

// writeBinaryString is BinaryWriter.Write(string): 7-bit encoded UTF-8 length, then bytes.
func writeBinaryString(b *bytes.Buffer, s string) {
	n := uint32(len(s))
	for n >= 0x80 {
		b.WriteByte(byte(n) | 0x80)
		n >>= 7
	}
	b.WriteByte(byte(n))
	b.WriteString(s)
}

func (pr *Protector) aadFor(id guid) []byte {
	a := append([]byte(nil), pr.aad...)
	copy(a[4:20], id[:])
	return a
}

// Protect is IDataProtector.Protect(string): base64url of the protected UTF-8 bytes.
func (pr *Protector) Protect(plaintext string) (string, error) {
	if !utf8.ValidString(plaintext) {
		return "", genericErr(nil)
	}
	out, err := pr.ProtectBytes([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(out), nil
}

// ProtectBytes is IDataProtector.Protect(byte[]).
func (pr *Protector) ProtectBytes(plaintext []byte) ([]byte, error) {
	ring, err := pr.p.currentRing(false)
	if err != nil {
		if isCrypto(err) {
			return nil, err
		}
		return nil, cryptoErr("An error occurred while trying to encrypt the provided data. Refer to the inner exception for more information.", err)
	}
	k := ring.defaultKey
	body, err := k.enc.encrypt(plaintext, pr.aadFor(k.id))
	if err != nil {
		return nil, cryptoErr("An error occurred while trying to encrypt the provided data. Refer to the inner exception for more information.", err)
	}
	out := make([]byte, 0, 20+len(body))
	out = binary.BigEndian.AppendUint32(out, magicHeader)
	out = append(out, k.id[:]...)
	out = append(out, body...)
	return out, nil
}

// Unprotect is IDataProtector.Unprotect(string).
func (pr *Protector) Unprotect(protected string) (string, error) {
	data, err := dotnet.Base64UrlDecode(protected)
	if err != nil {
		return "", genericErr(err)
	}
	plain, err := pr.UnprotectBytes(data)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(plain) {
		return "", genericErr(nil)
	}
	return string(plain), nil
}

// UnprotectBytes is IDataProtector.Unprotect(byte[]).
func (pr *Protector) UnprotectBytes(data []byte) ([]byte, error) {
	plain, err := pr.unprotectBytes(data)
	if err != nil {
		if !isCrypto(err) {
			err = cryptoErr("The provided payload could not be decrypted. Refer to the inner exception for more information.", err)
		}
		return nil, err
	}
	return plain, nil
}

func (pr *Protector) unprotectBytes(data []byte) ([]byte, error) {
	if len(data) < 20 {
		return nil, cryptoErr("The provided payload cannot be decrypted because it was not protected with this protection provider."+dpWarn, nil)
	}
	magic := binary.BigEndian.Uint32(data[0:4])
	if magic&0xFFFFFFF0 != magicHeader {
		return nil, cryptoErr("The provided payload cannot be decrypted because it was not protected with this protection provider."+dpWarn, nil)
	}
	if magic&0xF != 0 {
		return nil, cryptoErr("The provided payload cannot be decrypted because it was protected with a newer version of the protection provider.", nil)
	}
	var id guid
	copy(id[:], data[4:20])
	ring, err := pr.p.currentRing(false)
	if err != nil {
		return nil, err
	}
	k := ring.keys[id]
	if k == nil && time.Now().UTC().Before(pr.p.autoRefresh) {
		if ring, err = pr.p.currentRing(true); err != nil {
			return nil, err
		}
		k = ring.keys[id]
	}
	if k == nil {
		return nil, cryptoErr("The key "+braced(id)+" was not found in the key ring."+dpWarn, nil)
	}
	if k.enc == nil { // KeyHolder.GetEncryptorInstance -> Key.CreateEncryptor -> Descriptor
		return nil, pr.p.descriptor(k)
	}
	if k.revoked {
		return nil, cryptoErr("The key "+braced(id)+" has been revoked."+dpWarn, nil)
	}
	return k.enc.decrypt(data[20:], pr.aadFor(id))
}

// ---- ManagedAuthenticatedEncryptor (AES-256-CBC + HMACSHA256, SP800-108 CTR HMACSHA512) ----

type encryptor struct {
	kdk           []byte
	contextHeader []byte
}

const (
	encKeyLen = 32
	blockLen  = 16
	macKeyLen = 32
	macLen    = 32
)

func newEncryptor(kdk []byte) *encryptor {
	e := &encryptor{kdk: kdk}
	h := make([]byte, 0, 18+blockLen+macLen)
	h = append(h, 0, 0)
	for _, v := range []uint32{encKeyLen, blockLen, macKeyLen, macLen} {
		h = binary.BigEndian.AppendUint32(h, v)
	}
	keys := deriveKeys(nil, nil, nil, encKeyLen+macKeyLen)
	block, _ := aes.NewCipher(keys[:encKeyLen])
	ct := make([]byte, blockLen)
	pad := bytes.Repeat([]byte{blockLen}, blockLen)
	cipher.NewCBCEncrypter(block, make([]byte, blockLen)).CryptBlocks(ct, pad)
	h = append(h, ct...)
	m := hmac.New(sha256.New, keys[encKeyLen:])
	h = m.Sum(h)
	e.contextHeader = h
	return e
}

// deriveKeys is ManagedSP800_108_CTR_HMACSHA512.DeriveKeys.
func deriveKeys(kdk, label, context []byte, n int) []byte {
	mac := hmac.New(sha512.New, kdk)
	msg := make([]byte, 4+len(label)+1+len(context)+4)
	copy(msg[4:], label)
	copy(msg[4+len(label)+1:], context)
	binary.BigEndian.PutUint32(msg[len(msg)-4:], uint32(n*8))
	out := make([]byte, 0, n)
	for i := uint32(1); len(out) < n; i++ {
		binary.BigEndian.PutUint32(msg[0:4], i)
		mac.Reset()
		mac.Write(msg)
		out = append(out, mac.Sum(nil)...)
	}
	return out[:n]
}

func (e *encryptor) subkeys(aad, keyModifier []byte) (encKey, macKey []byte) {
	ctx := append(append([]byte(nil), e.contextHeader...), keyModifier...)
	k := deriveKeys(e.kdk, aad, ctx, encKeyLen+macKeyLen)
	return k[:encKeyLen], k[encKeyLen:]
}

func (e *encryptor) encrypt(plain, aad []byte) ([]byte, error) {
	keyModifier := make([]byte, 16)
	iv := make([]byte, blockLen)
	rand.Read(keyModifier)
	rand.Read(iv)
	encKey, macKey := e.subkeys(aad, keyModifier)
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	padLen := blockLen - len(plain)%blockLen
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(padLen)}, padLen)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	out := append(append(append([]byte(nil), keyModifier...), iv...), ct...)
	m := hmac.New(sha256.New, macKey)
	m.Write(out[16:])
	return m.Sum(out), nil
}

func (e *encryptor) decrypt(payload, aad []byte) ([]byte, error) {
	invalid := cryptoErr("The payload was invalid."+dpWarn, nil)
	if len(payload) < 16+blockLen+macLen {
		return nil, invalid
	}
	keyModifier := payload[:16]
	iv := payload[16 : 16+blockLen]
	macStart := len(payload) - macLen
	encKey, macKey := e.subkeys(aad, keyModifier)
	m := hmac.New(sha256.New, macKey)
	m.Write(payload[16:macStart])
	if subtle.ConstantTimeCompare(m.Sum(nil), payload[macStart:]) != 1 {
		return nil, invalid
	}
	ct := payload[16+blockLen : macStart]
	if len(ct)%blockLen != 0 || len(ct) == 0 {
		return nil, cryptoErr("The input data is not a complete block.", nil)
	}
	block, _ := aes.NewCipher(encKey)
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)
	n := int(plain[len(plain)-1])
	if n == 0 || n > blockLen || n > len(plain) {
		return nil, cryptoErr("Padding is invalid and cannot be removed.", nil)
	}
	for _, b := range plain[len(plain)-n:] {
		if int(b) != n {
			return nil, cryptoErr("Padding is invalid and cannot be removed.", nil)
		}
	}
	return plain[:len(plain)-n], nil
}

// typeLoadError approximates the activator's failure for an unknown descriptor deserializer type.
func typeLoadError(typeName string) error {
	typ, asm, hasAsm := strings.Cut(typeName, ",")
	if hasAsm {
		simple, _, _ := strings.Cut(asm, ",")
		simple = strings.TrimSpace(simple)
		if simple != "Microsoft.AspNetCore.DataProtection" {
			return dotnet.NewException("FileNotFoundException", "Could not load file or assembly '"+simple+", Culture=neutral, PublicKeyToken=null'. The system cannot find the file specified.\n")
		}
		return dotnet.NewException("TypeLoadException", "Could not load type '"+strings.TrimSpace(typ)+"' from assembly 'Microsoft.AspNetCore.DataProtection, Version=9.0.0.0, Culture=neutral, PublicKeyToken=adb9793829ddae60'.")
	}
	return dotnet.NewException("TypeLoadException", "Could not load type '"+strings.TrimSpace(typ)+"'.")
}
