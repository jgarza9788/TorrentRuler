package yamlx

import (
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- LookAheadBuffer (capacity 1024 over a StringReader) ----

type lookAhead struct {
	input      []uint16
	pos        int // StringReader position
	buffer     [2048]uint16
	blockSize  int
	mask       int
	firstIndex int
	writeOff   int
	count      int
	endOfInput bool
}

func newLookAhead(input []uint16) *lookAhead {
	return &lookAhead{input: input, blockSize: 1024, mask: 2047}
}

func (b *lookAhead) EndOfInput() bool { return b.endOfInput && b.count == 0 }

func (b *lookAhead) read(off, n int) int {
	rem := len(b.input) - b.pos
	if n > rem {
		n = rem
	}
	copy(b.buffer[off:off+n], b.input[b.pos:b.pos+n])
	b.pos += n
	return n
}

func (b *lookAhead) Peek(offset int) uint16 {
	if offset >= b.count {
		b.fill()
	}
	if offset < b.count {
		return b.buffer[(b.firstIndex+offset)&b.mask]
	}
	return 0
}

func (b *lookAhead) Cache(length int) {
	if length >= b.count {
		b.fill()
	}
}

func (b *lookAhead) fill() {
	if b.endOfInput {
		return
	}
	num := b.blockSize
	for {
		n := b.read(b.writeOff, num)
		if n == 0 {
			b.endOfInput = true
			return
		}
		num -= n
		b.writeOff += n
		b.count += n
		if num <= 0 {
			break
		}
	}
	if b.writeOff == len(b.buffer) {
		b.writeOff = 0
	}
}

func (b *lookAhead) Skip(length int) {
	b.firstIndex = (b.firstIndex + length) & b.mask
	b.count -= length
}

// ---- Cursor ----

type cursor struct{ Index, Line, LineOffset int64 }

func newCursor() cursor { return cursor{Line: 1} }

func (c *cursor) Mark() Mark { return Mark{c.Index, c.Line, c.LineOffset + 1} }
func (c *cursor) Skip()      { c.Index++; c.LineOffset++ }
func (c *cursor) SkipLineByOffset(off int) {
	c.Index += int64(off)
	c.Line++
	c.LineOffset = 0
}
func (c *cursor) ForceSkipLineAfterNonBreak() {
	if c.LineOffset != 0 {
		c.Line++
		c.LineOffset = 0
	}
}

// ---- tokens ----

type tokKind int

const (
	tStreamStart tokKind = iota
	tStreamEnd
	tVersionDirective
	tTagDirective
	tDocumentStart
	tDocumentEnd
	tBlockSequenceStart
	tBlockMappingStart
	tBlockEnd
	tFlowSequenceStart
	tFlowSequenceEnd
	tFlowMappingStart
	tFlowMappingEnd
	tBlockEntry
	tFlowEntry
	tKey
	tValue
	tAlias
	tAnchor
	tTag
	tScalar
	tError
)

// ScalarStyle is YamlDotNet.Core.ScalarStyle.
type ScalarStyle int

const (
	StyleAny ScalarStyle = iota
	StylePlain
	StyleSingleQuoted
	StyleDoubleQuoted
	StyleLiteral
	StyleFolded
	StyleForcePlain
)

type token struct {
	kind       tokKind
	start, end Mark
	value      string // scalar text, error message, anchor/alias name
	style      ScalarStyle
	isKey      bool
	handle     string // tag / tag directive handle
	suffix     string // tag suffix / tag directive prefix
	major      int
	minor      int
}

type simpleKey struct {
	isPossible  bool
	isRequired  bool
	tokenNumber int
	cur         cursor
}

func (k *simpleKey) Mark() Mark { return k.cur.Mark() }

// ---- Scanner ----

type scanner struct {
	buf                          *lookAhead
	cur                          cursor
	indents                      []int64
	tokens                       []*token
	simpleKeys                   []*simpleKey
	streamStartProduced          bool
	streamEndProduced            bool
	plainScalarFollowedByComment bool
	flowCollectionFetched        bool
	startFlowCollectionFetched   bool
	indent                       int64
	flowScalarFetched            bool
	simpleKeyAllowed             bool
	flowLevel                    int
	tokensParsed                 int
	tokenAvailable               bool
	previous                     *token
	previousAnchor               *token
	lastScalar                   *token
	maxKeySize                   int
	current                      *token
}

func newScanner(input []uint16) *scanner {
	return &scanner{buf: newLookAhead(input), cur: newCursor(), indent: -1, maxKeySize: 1024}
}

// character analysis

func (s *scanner) peek(off int) uint16          { return s.buf.Peek(off) }
func (s *scanner) check(c uint16, off int) bool { return s.peek(off) == c }
func (s *scanner) checkAny(set string, off int) bool {
	c := s.peek(off)
	for _, r := range set {
		if uint16(r) == c {
			return true
		}
	}
	return false
}
func (s *scanner) isAlphaNumDashUnderscore(off int) bool {
	c := s.peek(off)
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || c == '-'
}
func (s *scanner) isDigit(off int) bool { c := s.peek(off); return c >= '0' && c <= '9' }
func (s *scanner) asDigit(off int) int  { return int(s.peek(off)) - 48 }
func (s *scanner) isHex(off int) bool {
	c := s.peek(off)
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')
}
func (s *scanner) asHex(off int) int32 {
	c := int32(s.peek(off))
	if c <= '9' {
		return c - 48
	}
	if c <= 'F' {
		return c - 65 + 10
	}
	return c - 97 + 10
}
func (s *scanner) isSpace(off int) bool { return s.check(' ', off) }
func (s *scanner) isZero(off int) bool  { return s.check(0, off) }
func (s *scanner) isTab(off int) bool   { return s.check('\t', off) }
func (s *scanner) isWhite(off int) bool { return s.isSpace(off) || s.isTab(off) }
func (s *scanner) isBreak(off int) bool { return s.checkAny("\r\n\u0085\u2028\u2029", off) }
func (s *scanner) isCrLf(off int) bool  { return s.check('\r', off) && s.check('\n', off+1) }
func (s *scanner) isBreakOrZero(off int) bool {
	return s.isBreak(off) || s.isZero(off)
}
func (s *scanner) isWhiteBreakOrZero(off int) bool {
	return s.isWhite(off) || s.isBreakOrZero(off)
}
func (s *scanner) endOfInput() bool { return s.buf.EndOfInput() }

func (s *scanner) isDocumentStart() bool {
	return !s.endOfInput() && s.cur.LineOffset == 0 && s.check('-', 0) && s.check('-', 1) && s.check('-', 2) && s.isWhiteBreakOrZero(3)
}

func (s *scanner) isDocumentEnd() bool {
	return !s.endOfInput() && s.cur.LineOffset == 0 && s.check('.', 0) && s.check('.', 1) && s.check('.', 2) && s.isWhiteBreakOrZero(3)
}

func (s *scanner) isDocumentIndicator() bool { return s.isDocumentStart() || s.isDocumentEnd() }

// token queue (InsertionQueue)

func (s *scanner) enqueue(t *token) { s.tokens = append(s.tokens, t) }

func (s *scanner) insert(index int, t *token) {
	if index > len(s.tokens) {
		throw(invalidOp("Cannot insert outside of the bounds of the queue"))
	}
	if index < 0 {
		panic("yamlx: negative token insertion index")
	}
	s.tokens = append(s.tokens, nil)
	copy(s.tokens[index+1:], s.tokens[index:])
	s.tokens[index] = t
}

// MoveNextWithoutConsuming / ConsumeCurrent (IScanner)

func (s *scanner) MoveNextWithoutConsuming() bool {
	if !s.tokenAvailable && !s.streamEndProduced {
		s.fetchMoreTokens()
	}
	if len(s.tokens) > 0 {
		s.current = s.tokens[0]
		s.tokens = s.tokens[1:]
		s.tokenAvailable = false
		return true
	}
	s.current = nil
	return false
}

func (s *scanner) ConsumeCurrent() {
	s.tokensParsed++
	s.tokenAvailable = false
	s.previous = s.current
	s.current = nil
}

func (s *scanner) CurrentPosition() Mark { return s.cur.Mark() }

func (s *scanner) readCurrentCharacter() uint16 {
	c := s.peek(0)
	s.skip()
	return c
}

func (s *scanner) readLine() uint16 {
	if s.checkAny("\r\n\u0085", 0) {
		s.skipLine()
		return '\n'
	}
	c := s.peek(0)
	s.skipLine()
	return c
}

func (s *scanner) fetchMoreTokens() {
	for {
		need := false
		if len(s.tokens) == 0 {
			need = true
		} else {
			for i := len(s.simpleKeys) - 1; i >= 0; i-- {
				k := s.simpleKeys[i]
				if k.isPossible && k.tokenNumber == s.tokensParsed {
					need = true
					break
				}
			}
		}
		if !need {
			break
		}
		s.fetchNextToken()
	}
	s.tokenAvailable = true
}

func startsWith(b []uint16, c uint16) bool { return len(b) > 0 && b[0] == c }

func (s *scanner) staleSimpleKeys() {
	for i := len(s.simpleKeys) - 1; i >= 0; i-- {
		k := s.simpleKeys[i]
		if k.isPossible && (k.cur.Line < s.cur.Line || k.cur.Index+int64(s.maxKeySize) < s.cur.Index) {
			if k.isRequired {
				m := s.cur.Mark()
				s.enqueue(&token{kind: tError, value: "While scanning a simple key, could not find expected ':'.", start: m, end: m})
			}
			k.isPossible = false
		}
	}
}

func (s *scanner) fetchNextToken() {
	if !s.streamStartProduced {
		s.fetchStreamStart()
		return
	}
	s.scanToNextToken()
	s.staleSimpleKeys()
	s.unrollIndent(s.cur.LineOffset)
	s.buf.Cache(4)
	if s.buf.EndOfInput() {
		s.lastScalar = nil
		s.fetchStreamEnd()
	}
	if s.cur.LineOffset == 0 && s.check('%', 0) {
		s.lastScalar = nil
		s.fetchDirective()
		return
	}
	if s.isDocumentStart() {
		s.lastScalar = nil
		s.fetchDocumentIndicator(true)
		return
	}
	if s.isDocumentEnd() {
		s.lastScalar = nil
		s.fetchDocumentIndicator(false)
		return
	}
	if s.check('[', 0) {
		s.lastScalar = nil
		s.fetchFlowCollectionStart(true)
		return
	}
	if s.check('{', 0) {
		s.lastScalar = nil
		s.fetchFlowCollectionStart(false)
		return
	}
	if s.check(']', 0) {
		s.lastScalar = nil
		s.fetchFlowCollectionEnd(true)
		return
	}
	if s.check('}', 0) {
		s.lastScalar = nil
		s.fetchFlowCollectionEnd(false)
		return
	}
	if s.check(',', 0) {
		s.lastScalar = nil
		s.fetchFlowEntry()
		return
	}
	if s.check('-', 0) {
		if s.isWhiteBreakOrZero(1) {
			s.fetchBlockEntry()
			return
		}
		if s.flowLevel > 0 && s.checkAny(",[]{}", 1) {
			s.enqueue(&token{kind: tError, value: "Invalid key indicator format.", start: s.cur.Mark(), end: s.cur.Mark()})
		}
	}
	if s.check('?', 0) && (s.flowLevel > 0 || s.isWhiteBreakOrZero(1)) && s.isWhiteBreakOrZero(1) {
		s.fetchKey()
	} else if s.check(':', 0) && (s.flowLevel > 0 || s.isWhiteBreakOrZero(1)) && (!s.simpleKeyAllowed || s.flowLevel <= 0) &&
		(!s.flowScalarFetched || !s.check(':', 1)) &&
		(s.isWhiteBreakOrZero(1) || s.check(',', 1) || s.flowScalarFetched || s.flowCollectionFetched || s.startFlowCollectionFetched) {
		if s.lastScalar != nil {
			s.lastScalar.isKey = true
			s.lastScalar = nil
		}
		s.fetchValue()
	} else if s.check('*', 0) {
		s.fetchAnchor(true)
	} else if s.check('&', 0) {
		s.fetchAnchor(false)
	} else if s.check('!', 0) {
		s.fetchTag()
	} else if s.check('|', 0) && s.flowLevel == 0 {
		s.fetchBlockScalar(true)
	} else if s.check('>', 0) && s.flowLevel == 0 {
		s.fetchBlockScalar(false)
	} else if s.check('\'', 0) {
		s.fetchQuotedScalar(true)
	} else if s.check('"', 0) {
		s.fetchQuotedScalar(false)
	} else if (!s.isWhiteBreakOrZero(0) && !s.checkAny("-?:,[]{}#&*!|>'\"%@`", 0)) ||
		(s.check('-', 0) && !s.isWhite(1)) ||
		(s.checkAny("?:", 0) && !s.isWhiteBreakOrZero(1)) ||
		(s.simpleKeyAllowed && s.flowLevel > 0) {
		if s.plainScalarFollowedByComment {
			m := s.cur.Mark()
			s.enqueue(&token{kind: tError, value: "While scanning plain scalar, found a comment between adjacent scalars.", start: m, end: m})
		}
		if (s.flowScalarFetched || (s.flowCollectionFetched && !s.startFlowCollectionFetched)) && s.check(':', 0) {
			s.skip()
		}
		s.flowScalarFetched = false
		s.flowCollectionFetched = false
		s.startFlowCollectionFetched = false
		s.plainScalarFollowedByComment = false
		s.fetchPlainScalar()
	} else {
		if s.simpleKeyAllowed && s.indent >= s.cur.LineOffset && s.isTab(0) {
			throw(syntaxErr(emptyMark, emptyMark, "While scanning a mapping, found invalid tab as indentation."))
		}
		if !s.isWhiteBreakOrZero(0) {
			start := s.cur.Mark()
			s.skip()
			throw(syntaxErr(start, s.cur.Mark(), "While scanning for the next token, found character that cannot start any token."))
		}
		s.skip()
	}
}

func (s *scanner) checkWhiteSpace() bool {
	if !s.check(' ', 0) {
		if s.flowLevel > 0 || !s.simpleKeyAllowed {
			return s.check('\t', 0)
		}
		return false
	}
	return true
}

func (s *scanner) skip() {
	s.cur.Skip()
	s.buf.Skip(1)
}

func (s *scanner) skipLine() {
	if s.isCrLf(0) {
		s.cur.SkipLineByOffset(2)
		s.buf.Skip(2)
	} else if s.isBreak(0) {
		s.cur.SkipLineByOffset(1)
		s.buf.Skip(1)
	} else if !s.isZero(0) {
		throw(invalidOp("Not at a break."))
	}
}

func (s *scanner) scanToNextToken() {
	for {
		if s.checkWhiteSpace() {
			s.skip()
			continue
		}
		s.processComment()
		if s.isBreak(0) {
			s.skipLine()
			if s.flowLevel == 0 {
				s.simpleKeyAllowed = true
			}
			continue
		}
		break
	}
}

// processComment skips a comment (comments are not reported: SkipComments is true).
func (s *scanner) processComment() {
	if !s.check('#', 0) {
		return
	}
	s.skip()
	for s.isSpace(0) {
		s.skip()
	}
	for !s.isBreakOrZero(0) {
		s.readCurrentCharacter()
	}
}

func (s *scanner) fetchStreamStart() {
	s.simpleKeys = append(s.simpleKeys, &simpleKey{cur: newCursor()})
	s.simpleKeyAllowed = true
	s.streamStartProduced = true
	m := s.cur.Mark()
	s.enqueue(&token{kind: tStreamStart, start: m, end: m})
}

func (s *scanner) unrollIndent(column int64) {
	if s.flowLevel == 0 {
		for s.indent > column {
			m := s.cur.Mark()
			s.enqueue(&token{kind: tBlockEnd, start: m, end: m})
			s.indent = s.indents[len(s.indents)-1]
			s.indents = s.indents[:len(s.indents)-1]
		}
	}
}

func (s *scanner) fetchStreamEnd() {
	s.cur.ForceSkipLineAfterNonBreak()
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	s.streamEndProduced = true
	m := s.cur.Mark()
	s.enqueue(&token{kind: tStreamEnd, start: m, end: m})
}

func (s *scanner) fetchDirective() {
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	if t := s.scanDirective(); t != nil {
		s.enqueue(t)
	}
}

func (s *scanner) scanDirective() *token {
	start := s.cur.Mark()
	s.skip()
	name := s.scanDirectiveName(start)
	var result *token
	switch name {
	case "YAML":
		p := s.previous
		if p == nil || (p.kind != tDocumentStart && p.kind != tStreamStart && p.kind != tDocumentEnd) {
			throw(semanticErr(start, s.cur.Mark(), "While scanning a version directive, did not find preceding <document end>."))
		}
		result = s.scanVersionDirectiveValue(start)
	case "TAG":
		result = s.scanTagDirectiveValue(start)
	default:
		for !s.endOfInput() && !s.check('#', 0) && !s.isBreak(0) {
			s.skip()
		}
		return nil
	}
	for s.isWhite(0) {
		s.skip()
	}
	s.processComment()
	if !s.isBreakOrZero(0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a directive, did not find expected comment or line break."))
	}
	if s.isBreak(0) {
		s.skipLine()
	}
	return result
}

func (s *scanner) fetchDocumentIndicator(isStart bool) {
	s.unrollIndent(-1)
	s.removeSimpleKey()
	s.simpleKeyAllowed = false
	start := s.cur.Mark()
	s.skip()
	s.skip()
	s.skip()
	if isStart {
		s.enqueue(&token{kind: tDocumentStart, start: start, end: s.cur.Mark()})
		return
	}
	var errTok *token
	for !s.endOfInput() && !s.isBreak(0) && !s.check('#', 0) {
		if !s.isWhite(0) {
			errTok = &token{kind: tError, value: "While scanning a document end, found invalid content after '...' marker.", start: start, end: s.cur.Mark()}
			break
		}
		s.skip()
	}
	s.enqueue(&token{kind: tDocumentEnd, start: start, end: start})
	if errTok != nil {
		s.enqueue(errTok)
	}
}

func (s *scanner) fetchFlowCollectionStart(isSeq bool) {
	s.saveSimpleKey()
	s.increaseFlowLevel()
	s.simpleKeyAllowed = true
	start := s.cur.Mark()
	s.skip()
	k := tFlowMappingStart
	if isSeq {
		k = tFlowSequenceStart
	}
	s.enqueue(&token{kind: k, start: start, end: start})
	s.startFlowCollectionFetched = true
}

func (s *scanner) increaseFlowLevel() {
	s.simpleKeys = append(s.simpleKeys, &simpleKey{cur: newCursor()})
	s.flowLevel++
}

func (s *scanner) fetchFlowCollectionEnd(isSeq bool) {
	s.removeSimpleKey()
	s.decreaseFlowLevel()
	s.simpleKeyAllowed = false
	start := s.cur.Mark()
	s.skip()
	var errTok, item *token
	if isSeq {
		if s.check('#', 0) {
			errTok = &token{kind: tError, value: "While scanning a flow sequence end, found invalid comment after ']'.", start: start, end: start}
		}
		item = &token{kind: tFlowSequenceEnd, start: start, end: start}
	} else {
		item = &token{kind: tFlowMappingEnd, start: start, end: start}
	}
	s.enqueue(item)
	if errTok != nil {
		s.enqueue(errTok)
	}
	s.flowCollectionFetched = true
}

func (s *scanner) decreaseFlowLevel() {
	if s.flowLevel > 0 {
		s.flowLevel--
		s.simpleKeys = s.simpleKeys[:len(s.simpleKeys)-1]
	}
}

func (s *scanner) fetchFlowEntry() {
	s.removeSimpleKey()
	s.simpleKeyAllowed = true
	start := s.cur.Mark()
	s.skip()
	end := s.cur.Mark()
	if s.check('#', 0) {
		s.enqueue(&token{kind: tError, value: "While scanning a flow entry, found invalid comment after comma.", start: start, end: end})
	} else {
		s.enqueue(&token{kind: tFlowEntry, start: start, end: end})
	}
}

func (s *scanner) fetchBlockEntry() {
	if s.flowLevel == 0 {
		if !s.simpleKeyAllowed {
			if s.previousAnchor != nil && s.previousAnchor.end.Line == s.cur.Line {
				throw(semanticErr(s.previousAnchor.start, s.previousAnchor.end, "Anchor before sequence entry on same line is not allowed."))
			}
			m := s.cur.Mark()
			s.enqueue(&token{kind: tError, value: "Block sequence entries are not allowed in this context.", start: m, end: m})
		}
		s.rollIndent(s.cur.LineOffset, -1, true, s.cur.Mark())
	}
	s.removeSimpleKey()
	s.simpleKeyAllowed = true
	start := s.cur.Mark()
	s.skip()
	s.enqueue(&token{kind: tBlockEntry, start: start, end: s.cur.Mark()})
}

func (s *scanner) fetchKey() {
	if s.flowLevel == 0 {
		if !s.simpleKeyAllowed {
			m := s.cur.Mark()
			throw(syntaxErr(m, m, "Mapping keys are not allowed in this context."))
		}
		s.rollIndent(s.cur.LineOffset, -1, false, s.cur.Mark())
	}
	s.removeSimpleKey()
	s.simpleKeyAllowed = s.flowLevel == 0
	start := s.cur.Mark()
	s.skip()
	s.enqueue(&token{kind: tKey, start: start, end: s.cur.Mark()})
}

func (s *scanner) fetchValue() {
	k := s.simpleKeys[len(s.simpleKeys)-1]
	if k.isPossible {
		m := k.Mark()
		s.insert(k.tokenNumber-s.tokensParsed, &token{kind: tKey, start: m, end: m})
		s.rollIndent(k.cur.LineOffset, k.tokenNumber, false, m)
		k.isPossible = false
		s.simpleKeyAllowed = false
	} else {
		flag := s.flowLevel == 0
		if flag {
			if !s.simpleKeyAllowed {
				m := s.cur.Mark()
				s.enqueue(&token{kind: tError, value: "Mapping values are not allowed in this context.", start: m, end: m})
				return
			}
			s.rollIndent(s.cur.LineOffset, -1, false, s.cur.Mark())
			if s.cur.LineOffset == 0 && k.cur.LineOffset == 0 {
				m := k.Mark()
				s.insert(len(s.tokens), &token{kind: tKey, start: m, end: m})
				flag = false
			}
		}
		s.simpleKeyAllowed = flag
	}
	start := s.cur.Mark()
	s.skip()
	s.enqueue(&token{kind: tValue, start: start, end: s.cur.Mark()})
}

func (s *scanner) rollIndent(column int64, number int, isSeq bool, pos Mark) {
	if s.flowLevel <= 0 && s.indent < column {
		s.indents = append(s.indents, s.indent)
		s.indent = column
		k := tBlockMappingStart
		if isSeq {
			k = tBlockSequenceStart
		}
		item := &token{kind: k, start: pos, end: pos}
		if number == -1 {
			s.enqueue(item)
		} else {
			s.insert(number-s.tokensParsed, item)
		}
	}
}

func (s *scanner) fetchAnchor(isAlias bool) {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	s.enqueue(s.scanAnchor(isAlias))
}

func (s *scanner) scanAnchor(isAlias bool) *token {
	start := s.cur.Mark()
	s.skip()
	flag := false
	if isAlias {
		k := s.simpleKeys[len(s.simpleKeys)-1]
		flag = k.isRequired && k.isPossible
	}
	var b []uint16
	for !s.isWhiteBreakOrZero(0) && !s.checkAny("[]{},", 0) && (!flag || !s.check(':', 0) || !s.isWhiteBreakOrZero(1)) {
		b = append(b, s.readCurrentCharacter())
	}
	if len(b) == 0 || (!s.isWhiteBreakOrZero(0) && !s.checkAny("?:,]}%@`", 0)) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning an anchor or alias, found value containing disallowed: []{},"))
	}
	v := str16(b)
	if isAlias {
		return &token{kind: tAlias, value: v, start: start, end: s.cur.Mark()}
	}
	t := &token{kind: tAnchor, value: v, start: start, end: s.cur.Mark()}
	s.previousAnchor = t
	return t
}

func (s *scanner) fetchTag() {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	s.enqueue(s.scanTag())
}

func (s *scanner) scanTag() *token {
	start := s.cur.Mark()
	var handle, suffix string
	if s.check('<', 1) {
		handle = ""
		s.skip()
		s.skip()
		suffix = s.scanTagURI(nil, start)
		if !s.check('>', 0) {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, did not find the expected '>'."))
		}
		s.skip()
	} else {
		h := s.scanTagHandle(false, start)
		if len(h) > 1 && h[0] == '!' && h[len(h)-1] == '!' {
			handle = str16(h)
			suffix = s.scanTagURI(nil, start)
		} else {
			suffix = s.scanTagURI(h, start)
			handle = "!"
			if suffix == "" {
				suffix = handle
				handle = ""
			}
		}
	}
	if !s.isWhiteBreakOrZero(0) && !s.check(',', 0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, did not find expected whitespace, comma or line break."))
	}
	return &token{kind: tTag, handle: handle, suffix: suffix, start: start, end: s.cur.Mark()}
}

func (s *scanner) fetchBlockScalar(isLiteral bool) {
	s.saveSimpleKey()
	s.simpleKeyAllowed = true
	s.enqueue(s.scanBlockScalar(isLiteral))
}

func (s *scanner) scanBlockScalar(isLiteral bool) *token {
	var b, leadingBreak, trailingBreaks []uint16
	chomping := 0
	increment := 0
	var currentIndent int64
	leadingBlank := false
	var isFirstLine *bool
	bp := func(v bool) *bool { return &v }
	start := s.cur.Mark()
	s.skip()
	if s.checkAny("+-", 0) {
		if s.check('+', 0) {
			chomping = 1
		} else {
			chomping = -1
		}
		s.skip()
		if s.isDigit(0) {
			if s.check('0', 0) {
				throw(syntaxErr(start, s.cur.Mark(), "While scanning a block scalar, found an indentation indicator equal to 0."))
			}
			increment = s.asDigit(0)
			s.skip()
		}
	} else if s.isDigit(0) {
		if s.check('0', 0) {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a block scalar, found an indentation indicator equal to 0."))
		}
		increment = s.asDigit(0)
		s.skip()
		if s.checkAny("+-", 0) {
			if s.check('+', 0) {
				chomping = 1
			} else {
				chomping = -1
			}
			s.skip()
		}
	}
	if s.check('#', 0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a block scalar, found a comment without whtespace after '>' indicator."))
	}
	for s.isWhite(0) {
		s.skip()
	}
	s.processComment()
	if !s.isBreakOrZero(0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a block scalar, did not find expected comment or line break."))
	}
	if s.isBreak(0) {
		s.skipLine()
		if isFirstLine == nil {
			isFirstLine = bp(true)
		} else if *isFirstLine {
			isFirstLine = bp(false)
		}
	}
	end := s.cur.Mark()
	if increment != 0 {
		if s.indent >= 0 {
			currentIndent = s.indent + int64(increment)
		} else {
			currentIndent = int64(increment)
		}
	}
	currentIndent = s.scanBlockScalarBreaks(currentIndent, &trailingBreaks, isLiteral, &end, &isFirstLine)
	isFirstLine = bp(false)
	for s.cur.LineOffset == currentIndent && !s.isZero(0) && !s.isDocumentEnd() {
		isWhite := s.isWhite(0)
		if !isLiteral && startsWith(leadingBreak, '\n') && !leadingBlank && !isWhite {
			if len(trailingBreaks) == 0 {
				b = append(b, ' ')
			}
			leadingBreak = leadingBreak[:0]
		} else {
			b = append(b, leadingBreak...)
			leadingBreak = leadingBreak[:0]
		}
		b = append(b, trailingBreaks...)
		trailingBreaks = trailingBreaks[:0]
		leadingBlank = s.isWhite(0)
		for !s.isBreakOrZero(0) {
			b = append(b, s.readCurrentCharacter())
		}
		c := s.readLine()
		if c != 0 {
			leadingBreak = append(leadingBreak, c)
		}
		currentIndent = s.scanBlockScalarBreaks(currentIndent, &trailingBreaks, isLiteral, &end, &isFirstLine)
	}
	if chomping != -1 {
		b = append(b, leadingBreak...)
	}
	if chomping == 1 {
		b = append(b, trailingBreaks...)
	}
	style := StyleFolded
	if isLiteral {
		style = StyleLiteral
	}
	return &token{kind: tScalar, value: str16(b), style: style, start: start, end: end}
}

func (s *scanner) scanBlockScalarBreaks(currentIndent int64, breaks *[]uint16, isLiteral bool, end *Mark, isFirstLine **bool) int64 {
	var maxIndent int64
	firstLineIndent := int64(-1)
	*end = s.cur.Mark()
	for {
		if (currentIndent == 0 || s.cur.LineOffset < currentIndent) && s.isSpace(0) {
			s.skip()
			continue
		}
		if s.cur.LineOffset > maxIndent {
			maxIndent = s.cur.LineOffset
		}
		if !s.isBreak(0) {
			break
		}
		if *isFirstLine != nil && **isFirstLine {
			f := false
			*isFirstLine = &f
			firstLineIndent = s.cur.LineOffset
		}
		*breaks = append(*breaks, s.readLine())
		*end = s.cur.Mark()
	}
	if isLiteral && *isFirstLine != nil && **isFirstLine {
		n := s.cur.LineOffset
		i := 0
		for !s.isBreak(i) && s.isSpace(i) {
			i++
			n++
		}
		if s.isBreak(i) && n > s.cur.LineOffset {
			f := false
			*isFirstLine = &f
			firstLineIndent = n
		}
	}
	if isLiteral && firstLineIndent > 1 && currentIndent < firstLineIndent-1 {
		throw(semanticErr(*end, s.cur.Mark(), "While scanning a literal block scalar, found extra spaces in first line."))
	}
	if !isLiteral && maxIndent > s.cur.LineOffset && firstLineIndent > -1 {
		throw(semanticErr(*end, s.cur.Mark(), "While scanning a literal block scalar, found more spaces in lines above first content line."))
	}
	if currentIndent == 0 && (s.cur.LineOffset > 0 || s.indent > -1) {
		currentIndent = max(maxIndent, max(s.indent+1, 1))
	}
	return currentIndent
}

func (s *scanner) fetchQuotedScalar(single bool) {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	s.flowScalarFetched = s.flowLevel > 0
	item := s.scanFlowScalar(single)
	s.enqueue(item)
	s.lastScalar = item
	if !single && s.check('#', 0) {
		m := s.cur.Mark()
		s.enqueue(&token{kind: tError, value: "While scanning a flow sequence end, found invalid comment after double-quoted scalar.", start: m, end: m})
	}
}

var simpleEscapes = map[uint16]uint16{
	'0': 0, 'a': 7, 'b': 8, 't': 9, '\t': 9, 'n': 10, 'v': 11, 'f': 12, 'r': 13, 'e': 0x1b,
	' ': ' ', '"': '"', '\\': '\\', '/': '/', 'N': 0x85, '_': 0xa0, 'L': 0x2028, 'P': 0x2029,
}

func (s *scanner) scanFlowScalar(single bool) *token {
	start := s.cur.Mark()
	s.skip()
	var b, whitespaces, leadingBreak, trailingBreaks []uint16
	flag := false
	quote := uint16('"')
	if single {
		quote = '\''
	}
	for {
		if s.isDocumentIndicator() {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, found unexpected document indicator."))
		}
		if s.isZero(0) {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, found unexpected end of stream."))
		}
		if flag && !single && s.indent >= s.cur.LineOffset {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a multi-line double-quoted scalar, found wrong indentation."))
		}
		flag = false
		for !s.isWhiteBreakOrZero(0) {
			if single && s.check('\'', 0) && s.check('\'', 1) {
				b = append(b, '\'')
				s.skip()
				s.skip()
				continue
			}
			if s.check(quote, 0) {
				break
			}
			if !single && s.check('\\', 0) && s.isBreak(1) {
				s.skip()
				s.skipLine()
				flag = true
				break
			}
			if !single && s.check('\\', 0) {
				num := 0
				c := s.peek(1)
				switch c {
				case 'x':
					num = 2
				case 'u':
					num = 4
				case 'U':
					num = 8
				default:
					if e, ok := simpleEscapes[c]; ok {
						b = append(b, e)
						break
					}
					throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, found unknown escape character."))
				}
				s.skip()
				s.skip()
				if num <= 0 {
					continue
				}
				var code int32
				for i := 0; i < num; i++ {
					if !s.isHex(i) {
						throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, did not find expected hexadecimal number."))
					}
					code = (code << 4) + s.asHex(i)
				}
				if code >= 0xD800 && code <= 0xDFFF {
					for j := 0; j < num; j++ {
						s.skip()
					}
					if s.peek(0) != '\\' || (s.peek(1) != 'u' && s.peek(1) != 'U') {
						throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, found invalid Unicode surrogates."))
					}
					s.skip()
					if s.peek(0) != 'u' {
						num = 8
					} else {
						num = 4
					}
					s.skip()
					var low int32
					for k := 0; k < num; k++ {
						if !s.isHex(0) {
							throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, did not find expected hexadecimal number."))
						}
						low = (low << 4) + s.asHex(k)
					}
					for l := 0; l < num; l++ {
						s.skip()
					}
					code = convertToUtf32(uint16(code), uint16(low))
				} else {
					if code > 0x10FFFF {
						throw(syntaxErr(start, s.cur.Mark(), "While scanning a quoted scalar, found invalid Unicode character escape code."))
					}
					for m := 0; m < num; m++ {
						s.skip()
					}
				}
				b = append(b, convertFromUtf32(code)...)
			} else {
				b = append(b, s.readCurrentCharacter())
			}
		}
		if s.check(quote, 0) {
			break
		}
		for s.isWhite(0) || s.isBreak(0) {
			if s.isWhite(0) {
				if !flag {
					whitespaces = append(whitespaces, s.readCurrentCharacter())
				} else {
					s.skip()
				}
			} else if !flag {
				whitespaces = whitespaces[:0]
				leadingBreak = append(leadingBreak, s.readLine())
				flag = true
			} else {
				trailingBreaks = append(trailingBreaks, s.readLine())
			}
		}
		if flag {
			if startsWith(leadingBreak, '\n') {
				if len(trailingBreaks) == 0 {
					b = append(b, ' ')
				} else {
					b = append(b, trailingBreaks...)
				}
			} else {
				b = append(b, leadingBreak...)
				b = append(b, trailingBreaks...)
			}
			leadingBreak = leadingBreak[:0]
			trailingBreaks = trailingBreaks[:0]
		} else {
			b = append(b, whitespaces...)
			whitespaces = whitespaces[:0]
		}
	}
	s.skip()
	style := StyleDoubleQuoted
	if single {
		style = StyleSingleQuoted
	}
	return &token{kind: tScalar, value: str16(b), style: style, start: start, end: s.cur.Mark()}
}

// convertToUtf32 is char.ConvertToUtf32(high, low).
func convertToUtf32(high, low uint16) int32 {
	if high < 0xD800 || high > 0xDBFF {
		throw(argOutOfRange("highSurrogate", "A valid high surrogate character is between 0xd800 and 0xdbff, inclusive."))
	}
	if low < 0xDC00 || low > 0xDFFF {
		throw(argOutOfRange("lowSurrogate", "A valid low surrogate character is between 0xdc00 and 0xdfff, inclusive."))
	}
	return (int32(high)-0xD800)*0x400 + (int32(low) - 0xDC00) + 0x10000
}

// convertFromUtf32 is char.ConvertFromUtf32.
func convertFromUtf32(v int32) []uint16 {
	if v < 0 || v > 0x10FFFF || (v >= 0xD800 && v <= 0xDFFF) {
		throw(argOutOfRange("utf32", "A valid UTF32 value is between 0x000000 and 0x10ffff, inclusive, and should not include surrogate codepoint values (0x00d800 ~ 0x00dfff)."))
	}
	if v < 0x10000 {
		return []uint16{uint16(v)}
	}
	r1, r2 := utf16.EncodeRune(rune(v))
	return []uint16{uint16(r1), uint16(r2)}
}

func (s *scanner) fetchPlainScalar() {
	s.saveSimpleKey()
	s.simpleKeyAllowed = false
	multiline := false
	item := s.scanPlainScalar(&multiline)
	s.lastScalar = item
	if multiline && s.check(':', 0) && s.flowLevel == 0 && s.indent < s.cur.LineOffset {
		s.enqueue(&token{kind: tError, value: "While scanning a multiline plain scalar, found invalid mapping.", start: s.cur.Mark(), end: s.cur.Mark()})
	}
	s.enqueue(item)
}

func (s *scanner) scanPlainScalar(multiline *bool) *token {
	var b, whitespaces, leadingBreak, trailingBreaks []uint16
	flag := false
	num := s.indent + 1
	start := s.cur.Mark()
	end := start
	k := s.simpleKeys[len(s.simpleKeys)-1]
	for !s.isDocumentIndicator() {
		if s.check('#', 0) {
			if s.indent < 0 && s.flowLevel == 0 {
				s.plainScalarFollowedByComment = true
			}
			break
		}
		isAliasStart := s.check('*', 0) && (!k.isPossible || !k.isRequired)
		for !s.isWhiteBreakOrZero(0) {
			if (s.check(':', 0) && !isAliasStart && (s.isWhiteBreakOrZero(1) || (s.flowLevel > 0 && s.check(',', 1)))) || (s.flowLevel > 0 && s.checkAny(",[]{}", 0)) {
				if s.flowLevel == 0 && !k.isPossible {
					s.enqueue(&token{kind: tError, value: "While scanning a plain scalar value, found invalid mapping.", start: s.cur.Mark(), end: s.cur.Mark()})
				}
				break
			}
			if flag || len(whitespaces) > 0 {
				if flag {
					if startsWith(leadingBreak, '\n') {
						if len(trailingBreaks) == 0 {
							b = append(b, ' ')
						} else {
							b = append(b, trailingBreaks...)
						}
					} else {
						b = append(b, leadingBreak...)
						b = append(b, trailingBreaks...)
					}
					leadingBreak = leadingBreak[:0]
					trailingBreaks = trailingBreaks[:0]
					flag = false
				} else {
					b = append(b, whitespaces...)
					whitespaces = whitespaces[:0]
				}
			}
			if s.flowLevel > 0 && s.cur.LineOffset < num {
				throw(invalidOp(invalidOpDefault))
			}
			b = append(b, s.readCurrentCharacter())
			end = s.cur.Mark()
		}
		if !s.isWhite(0) && !s.isBreak(0) {
			break
		}
		for s.isWhite(0) || s.isBreak(0) {
			if s.isWhite(0) {
				if flag && s.cur.LineOffset < num && s.isTab(0) {
					throw(syntaxErr(start, s.cur.Mark(), "While scanning a plain scalar, found a tab character that violate indentation."))
				}
				if !flag {
					whitespaces = append(whitespaces, s.readCurrentCharacter())
				} else {
					s.skip()
				}
			} else {
				*multiline = true
				if !flag {
					whitespaces = whitespaces[:0]
					leadingBreak = append(leadingBreak, s.readLine())
					flag = true
				} else {
					trailingBreaks = append(trailingBreaks, s.readLine())
				}
			}
		}
		if s.flowLevel == 0 && s.cur.LineOffset < num {
			break
		}
	}
	if flag {
		s.simpleKeyAllowed = true
	}
	return &token{kind: tScalar, value: str16(b), style: StylePlain, start: start, end: end}
}

func (s *scanner) removeSimpleKey() {
	k := s.simpleKeys[len(s.simpleKeys)-1]
	if k.isPossible && k.isRequired {
		m := k.Mark()
		throw(syntaxErr(m, m, "While scanning a simple key, could not find expected ':'."))
	}
	k.isPossible = false
}

func (s *scanner) scanDirectiveName(start Mark) string {
	var b []uint16
	for s.isAlphaNumDashUnderscore(0) {
		b = append(b, s.readCurrentCharacter())
	}
	if len(b) == 0 {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a directive, could not find expected directive name."))
	}
	if s.endOfInput() {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a directive, found unexpected end of stream."))
	}
	if !s.isWhiteBreakOrZero(0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a directive, found unexpected non-alphabetical character."))
	}
	return str16(b)
}

func (s *scanner) skipWhitespaces() {
	for s.isWhite(0) {
		s.skip()
	}
}

func (s *scanner) scanVersionDirectiveValue(start Mark) *token {
	s.skipWhitespaces()
	major := s.scanVersionDirectiveNumber(start)
	if !s.check('.', 0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a %YAML directive, did not find expected digit or '.' character."))
	}
	s.skip()
	minor := s.scanVersionDirectiveNumber(start)
	return &token{kind: tVersionDirective, major: major, minor: minor, start: start, end: start}
}

func (s *scanner) scanTagDirectiveValue(start Mark) *token {
	s.skipWhitespaces()
	handle := str16(s.scanTagHandle(true, start))
	if !s.isWhite(0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a %TAG directive, did not find expected whitespace."))
	}
	s.skipWhitespaces()
	prefix := s.scanTagURI(nil, start)
	if !s.isWhiteBreakOrZero(0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a %TAG directive, did not find expected whitespace or line break."))
	}
	return newTagDirective(handle, prefix, start, start)
}

// newTagDirective is the Tokens.TagDirective constructor (with its argument validation).
func newTagDirective(handle, prefix string, start, end Mark) *token {
	if handle == "" {
		throw(dotnet.NewException("ArgumentNullException", "Tag handle must not be empty. (Parameter 'handle')"))
	}
	if !validTagHandle(handle) {
		throw(argException("handle", "Tag handle must start and end with '!' and contain alphanumerical characters only."))
	}
	if prefix == "" {
		throw(dotnet.NewException("ArgumentNullException", "Tag prefix must not be empty. (Parameter 'prefix')"))
	}
	return &token{kind: tTagDirective, handle: handle, suffix: prefix, start: start, end: end}
}

// validTagHandle is ^!([0-9A-Za-z_\-]*!)?$ ('$' also matching before a final '\n').
func validTagHandle(h string) bool {
	if len(h) > 0 && h[len(h)-1] == '\n' {
		h = h[:len(h)-1]
	}
	if h == "" || h[0] != '!' {
		return false
	}
	rest := h[1:]
	if rest == "" {
		return true
	}
	if rest[len(rest)-1] != '!' {
		return false
	}
	for _, c := range []byte(rest[:len(rest)-1]) {
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (s *scanner) scanTagURI(head []uint16, start Mark) string {
	var b []uint16
	if len(head) > 1 {
		b = append(b, head[1:]...)
	}
	for s.isAlphaNumDashUnderscore(0) || s.checkAny(";/?:@&=+$.!~*'()[]%", 0) || (s.check(',', 0) && !s.isBreak(1)) {
		if s.check('%', 0) {
			b = append(b, s.scanURIEscapes(start)...)
		} else if s.check('+', 0) {
			b = append(b, ' ')
			s.skip()
		} else {
			b = append(b, s.readCurrentCharacter())
		}
	}
	if len(b) == 0 {
		return ""
	}
	if b[len(b)-1] == ',' {
		m := s.cur.Mark()
		throw(syntaxErr(m, m, "Unexpected comma at end of tag"))
	}
	return str16(b)
}

func (s *scanner) scanURIEscapes(start Mark) []uint16 {
	var arr []byte
	width := 0
	for {
		if !s.check('%', 0) || !s.isHex(1) || !s.isHex(2) {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, did not find URI escaped octet."))
		}
		octet := (s.asHex(1) << 4) + s.asHex(2)
		if width == 0 {
			switch {
			case octet&0x80 == 0:
				width = 1
			case octet&0xE0 == 0xC0:
				width = 2
			case octet&0xF0 == 0xE0:
				width = 3
			case octet&0xF8 == 0xF0:
				width = 4
			}
			if width == 0 {
				throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, found an incorrect leading UTF-8 octet."))
			}
		} else if octet&0xC0 != 0x80 {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, found an incorrect trailing UTF-8 octet."))
		}
		arr = append(arr, byte(octet))
		s.skip()
		s.skip()
		s.skip()
		width--
		if width <= 0 {
			break
		}
	}
	text := to16(dotnet.DecodeUTF8(arr, false))
	if len(text) == 0 || len(text) > 2 {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, found an incorrect UTF-8 sequence."))
	}
	return text
}

func (s *scanner) scanTagHandle(isDirective bool, start Mark) []uint16 {
	if !s.check('!', 0) {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag, did not find expected '!'."))
	}
	var b []uint16
	b = append(b, s.readCurrentCharacter())
	for s.isAlphaNumDashUnderscore(0) {
		b = append(b, s.readCurrentCharacter())
	}
	if s.check('!', 0) {
		b = append(b, s.readCurrentCharacter())
	} else if isDirective && (len(b) != 1 || b[0] != '!') {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a tag directive, did not find expected '!'."))
	}
	return b
}

func (s *scanner) scanVersionDirectiveNumber(start Mark) int {
	n, digits := 0, 0
	for s.isDigit(0) {
		digits++
		if digits > 9 {
			throw(syntaxErr(start, s.cur.Mark(), "While scanning a %YAML directive, found extremely long version number."))
		}
		n = n*10 + s.asDigit(0)
		s.skip()
	}
	if digits == 0 {
		throw(syntaxErr(start, s.cur.Mark(), "While scanning a %YAML directive, did not find expected version number."))
	}
	return n
}

func (s *scanner) saveSimpleKey() {
	isRequired := s.flowLevel == 0 && s.indent == s.cur.LineOffset
	if s.simpleKeyAllowed {
		k := &simpleKey{isPossible: true, isRequired: isRequired, tokenNumber: s.tokensParsed + len(s.tokens), cur: s.cur}
		s.removeSimpleKey()
		s.simpleKeys[len(s.simpleKeys)-1] = k
	}
}

// ---- UTF-16 helpers ----

func to16(s string) []uint16 { return utf16.Encode([]rune(s)) }

// str16 turns UTF-16 code units into a Go string. Unpaired surrogates (which the scanner can
// only copy through from the input) become U+FFFD, as Go strings cannot hold them.
func str16(b []uint16) string { return string(utf16.Decode(b)) }
