package yamlx

import "github.com/jgarza9788/torrentruler/internal/dotnet"

// ---- events ----

type evKind int

const (
	evStreamStart evKind = iota
	evStreamEnd
	evDocumentStart
	evDocumentEnd
	evAlias
	evScalar
	evSequenceStart
	evSequenceEnd
	evMappingStart
	evMappingEnd
)

var evNames = [...]string{"StreamStart", "StreamEnd", "DocumentStart", "DocumentEnd", "AnchorAlias", "Scalar", "SequenceStart", "SequenceEnd", "MappingStart", "MappingEnd"}

// tagName is YamlDotNet.Core.TagName: nil is the empty (unspecified) tag.
type tagName = *string

type event struct {
	kind       evKind
	start, end Mark
	anchor     string // "" = none (an anchor is never empty)
	tag        tagName
	value      string
	style      ScalarStyle
	isKey      bool
}

func (e *event) isNode() bool {
	return e.kind == evScalar || e.kind == evSequenceStart || e.kind == evMappingStart
}

func (e *event) nestingIncrease() int {
	switch e.kind {
	case evStreamStart, evDocumentStart, evSequenceStart, evMappingStart:
		return 1
	case evStreamEnd, evDocumentEnd, evSequenceEnd, evMappingEnd:
		return -1
	}
	return 0
}

// newTagName is the TagName(string) constructor.
func newTagName(v string) tagName {
	if v == "" {
		throw(argException("value", "Tag value must not be empty."))
	}
	if v[0] != '!' && !IsWellFormedUriString(v) {
		throw(argException("value", "Global tags must be valid URIs."))
	}
	return &v
}

func tagIsNonSpecific(t tagName) bool { return t != nil && (*t == "!" || *t == "?") }

// ---- parser ----

type parserState int

const (
	psStreamStart parserState = iota
	psStreamEnd
	psImplicitDocumentStart
	psDocumentStart
	psDocumentContent
	psDocumentEnd
	psBlockNode
	psBlockNodeOrIndentlessSequence
	psFlowNode
	psBlockSequenceFirstEntry
	psBlockSequenceEntry
	psIndentlessSequenceEntry
	psBlockMappingFirstKey
	psBlockMappingKey
	psBlockMappingValue
	psFlowSequenceFirstEntry
	psFlowSequenceEntry
	psFlowSequenceEntryMappingKey
	psFlowSequenceEntryMappingValue
	psFlowSequenceEntryMappingEnd
	psFlowMappingFirstKey
	psFlowMappingKey
	psFlowMappingValue
	psFlowMappingEmptyValue
)

type tagDirective struct{ handle, prefix string }

type parser struct {
	states        []parserState
	tagDirectives []tagDirective
	state         parserState
	sc            *scanner
	currentToken  *token
	version       *token
	high, normal  []*event
	Current       *event
}

func newParser(input []uint16) *parser { return &parser{sc: newScanner(input)} }

func (p *parser) getCurrentToken() *token {
	if p.currentToken == nil {
		if p.sc.MoveNextWithoutConsuming() {
			p.currentToken = p.sc.current
		}
	}
	return p.currentToken
}

func (p *parser) enqueue(e *event) {
	if e.kind == evStreamStart || e.kind == evDocumentStart {
		p.high = append(p.high, e)
	} else {
		p.normal = append(p.normal, e)
	}
}

func (p *parser) pending() int { return len(p.high) + len(p.normal) }

func (p *parser) dequeue() *event {
	if len(p.high) > 0 {
		e := p.high[0]
		p.high = p.high[1:]
		return e
	}
	e := p.normal[0]
	p.normal = p.normal[1:]
	return e
}

// MoveNext advances to the next event.
func (p *parser) MoveNext() bool {
	if p.state == psStreamEnd {
		p.Current = nil
		return false
	}
	if p.pending() == 0 {
		p.enqueue(p.stateMachine())
	}
	p.Current = p.dequeue()
	return true
}

func (p *parser) popState() parserState {
	if len(p.states) == 0 {
		throw(invalidOp("Stack empty."))
	}
	s := p.states[len(p.states)-1]
	p.states = p.states[:len(p.states)-1]
	return s
}

func (p *parser) pushState(s parserState) { p.states = append(p.states, s) }

func (p *parser) stateMachine() *event {
	switch p.state {
	case psStreamStart:
		return p.parseStreamStart()
	case psImplicitDocumentStart:
		return p.parseDocumentStart(true)
	case psDocumentStart:
		return p.parseDocumentStart(false)
	case psDocumentContent:
		return p.parseDocumentContent()
	case psDocumentEnd:
		return p.parseDocumentEnd()
	case psBlockNode:
		return p.parseNode(true, false)
	case psBlockNodeOrIndentlessSequence:
		return p.parseNode(true, true)
	case psFlowNode:
		return p.parseNode(false, false)
	case psBlockSequenceFirstEntry:
		return p.parseBlockSequenceEntry(true)
	case psBlockSequenceEntry:
		return p.parseBlockSequenceEntry(false)
	case psIndentlessSequenceEntry:
		return p.parseIndentlessSequenceEntry()
	case psBlockMappingFirstKey:
		return p.parseBlockMappingKey(true)
	case psBlockMappingKey:
		return p.parseBlockMappingKey(false)
	case psBlockMappingValue:
		return p.parseBlockMappingValue()
	case psFlowSequenceFirstEntry:
		return p.parseFlowSequenceEntry(true)
	case psFlowSequenceEntry:
		return p.parseFlowSequenceEntry(false)
	case psFlowSequenceEntryMappingKey:
		return p.parseFlowSequenceEntryMappingKey()
	case psFlowSequenceEntryMappingValue:
		return p.parseFlowSequenceEntryMappingValue()
	case psFlowSequenceEntryMappingEnd:
		return p.parseFlowSequenceEntryMappingEnd()
	case psFlowMappingFirstKey:
		return p.parseFlowMappingKey(true)
	case psFlowMappingKey:
		return p.parseFlowMappingKey(false)
	case psFlowMappingValue:
		return p.parseFlowMappingValue(false)
	case psFlowMappingEmptyValue:
		return p.parseFlowMappingValue(true)
	}
	throw(invalidOp(invalidOpDefault))
	return nil
}

func (p *parser) skip() {
	if p.currentToken != nil {
		p.currentToken = nil
		p.sc.ConsumeCurrent()
	}
}

func is(t *token, k tokKind) bool { return t != nil && t.kind == k }

func startOf(t *token) Mark {
	if t == nil {
		return emptyMark
	}
	return t.start
}

func endOf(t *token) Mark {
	if t == nil {
		return emptyMark
	}
	return t.end
}

func (p *parser) parseStreamStart() *event {
	t := p.getCurrentToken()
	if !is(t, tStreamStart) {
		throw(semanticErr(startOf(t), endOf(t), "Did not find expected <stream-start>."))
	}
	p.skip()
	p.state = psImplicitDocumentStart
	return &event{kind: evStreamStart, start: t.start, end: t.end}
}

func (p *parser) parseDocumentStart(isImplicit bool) *event {
	if is(p.currentToken, tVersionDirective) {
		throw(syntaxErr(emptyMark, emptyMark, "While parsing a document start node, could not find document end marker before version directive."))
	}
	t := p.getCurrentToken()
	if !isImplicit {
		for is(t, tDocumentEnd) {
			p.skip()
			t = p.getCurrentToken()
		}
	}
	if t == nil {
		throw(syntaxErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a document start."))
	}
	if t.kind == tScalar && (p.state == psImplicitDocumentStart || p.state == psDocumentStart) {
		isImplicit = true
	}
	if (isImplicit && t.kind != tVersionDirective && t.kind != tTagDirective && t.kind != tDocumentStart && t.kind != tStreamEnd && t.kind != tDocumentEnd) || t.kind == tBlockMappingStart {
		var tags []tagDirective
		p.processDirectives(&tags)
		p.pushState(psDocumentEnd)
		p.state = psBlockNode
		return &event{kind: evDocumentStart, start: t.start, end: t.end}
	}
	if t.kind != tStreamEnd && t.kind != tDocumentEnd {
		start := t.start
		var tags []tagDirective
		p.processDirectives(&tags)
		t = p.getCurrentToken()
		if t == nil {
			throw(semanticErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a document start"))
		}
		if t.kind != tDocumentStart {
			throw(semanticErr(t.start, t.end, "Did not find expected <document start>."))
		}
		p.pushState(psDocumentEnd)
		p.state = psDocumentContent
		end := t.end
		p.skip()
		return &event{kind: evDocumentStart, start: start, end: end}
	}
	if t.kind == tDocumentEnd {
		p.skip()
	}
	p.state = psStreamEnd
	t = p.getCurrentToken()
	if t == nil {
		throw(semanticErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a document start"))
	}
	result := &event{kind: evStreamEnd, start: t.start, end: t.end}
	if p.sc.MoveNextWithoutConsuming() {
		throw(invalidOp("The scanner should contain no more tokens."))
	}
	return result
}

func containsHandle(list []tagDirective, h string) bool {
	for _, d := range list {
		if d.handle == h {
			return true
		}
	}
	return false
}

// addTagDirectives copies directives whose handle is not yet present (TagDirectiveCollection.Contains
// compares by key).
func addTagDirectives(dst *[]tagDirective, src []tagDirective) {
	for _, d := range src {
		if !containsHandle(*dst, d.handle) {
			*dst = append(*dst, d)
		}
	}
}

var defaultTagDirectives = []tagDirective{{"!", "!"}, {"!!", "tag:yaml.org,2002:"}}

func (p *parser) processDirectives(tags *[]tagDirective) *token {
	flag := false
	var result *token
	for {
		t := p.getCurrentToken()
		if is(t, tVersionDirective) {
			if p.version != nil {
				throw(semanticErr(t.start, t.end, "Found duplicate %YAML directive."))
			}
			if t.major != 1 || t.minor > 3 {
				throw(semanticErr(t.start, t.end, "Found incompatible YAML document."))
			}
			p.version = t
			result = t
			flag = true
		} else if is(t, tTagDirective) {
			if containsHandle(*tags, t.handle) {
				throw(semanticErr(t.start, t.end, "Found duplicate %TAG directive."))
			}
			*tags = append(*tags, tagDirective{t.handle, t.suffix})
			flag = true
		} else {
			break
		}
		p.skip()
	}
	if is(p.getCurrentToken(), tDocumentStart) && (p.version == nil || (p.version.major == 1 && p.version.minor > 1)) {
		if is(p.getCurrentToken(), tDocumentStart) && p.version == nil {
			p.version = &token{kind: tVersionDirective, major: 1, minor: 2, start: emptyMark, end: emptyMark}
		}
		flag = true
	}
	addTagDirectives(tags, defaultTagDirectives)
	if flag {
		p.tagDirectives = nil
	}
	addTagDirectives(&p.tagDirectives, *tags)
	return result
}

func (p *parser) parseDocumentContent() *event {
	t := p.getCurrentToken()
	if is(t, tVersionDirective) || is(t, tTagDirective) || is(t, tDocumentStart) || is(t, tDocumentEnd) || is(t, tStreamEnd) {
		p.state = p.popState()
		return emptyScalar(p.sc.CurrentPosition())
	}
	return p.parseNode(true, false)
}

func emptyScalar(pos Mark) *event {
	return &event{kind: evScalar, style: StylePlain, start: pos, end: pos}
}

func (p *parser) parseNode(isBlock, isIndentlessSequence bool) *event {
	if t := p.getCurrentToken(); is(t, tError) {
		throw(semanticErr(t.start, t.end, t.value))
	}
	t := p.getCurrentToken()
	if t == nil {
		throw(semanticErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a node"))
	}
	if t.kind == tAlias {
		p.state = p.popState()
		ev := &event{kind: evAlias, anchor: t.value, start: t.start, end: t.end}
		p.skip()
		return ev
	}
	start := t.start
	anchor := ""
	var tag tagName
	var anchorTok, tagTok *token
	for {
		if anchor == "" && t.kind == tAnchor {
			anchorTok = t
			anchor = t.value
			p.skip()
		} else {
			if tag != nil || t.kind != tTag {
				if t.kind == tAnchor {
					throw(semanticErr(t.start, t.end, "While parsing a node, found more than one anchor."))
				}
				if t.kind == tAlias {
					throw(semanticErr(t.start, t.end, "While parsing a node, did not find expected token."))
				}
				if t.kind != tError {
					break
				}
				if tagTok != nil && anchorTok != nil && anchor != "" {
					return &event{kind: evScalar, anchor: anchor, style: StyleAny, start: anchorTok.start, end: anchorTok.end}
				}
				throw(semanticErr(t.start, t.end, t.value))
			}
			tagTok = t
			if t.handle == "" {
				tag = newTagName(t.suffix)
			} else {
				prefix, ok := "", false
				for _, d := range p.tagDirectives {
					if d.handle == t.handle {
						prefix, ok = d.prefix, true
						break
					}
				}
				if !ok {
					throw(semanticErr(t.start, t.end, "While parsing a node, found undefined tag handle."))
				}
				tag = newTagName(prefix + t.suffix)
			}
			p.skip()
		}
		t = p.getCurrentToken()
		if t == nil {
			throw(semanticErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a node"))
		}
	}
	if isIndentlessSequence && is(p.getCurrentToken(), tBlockEntry) {
		p.state = psIndentlessSequenceEntry
		return &event{kind: evSequenceStart, anchor: anchor, tag: tag, start: start, end: t.end}
	}
	if t.kind == tScalar {
		p.state = p.popState()
		p.skip()
		ev := &event{kind: evScalar, anchor: anchor, tag: tag, value: t.value, style: t.style, start: start, end: t.end, isKey: t.isKey}
		if anchor != "" && p.sc.MoveNextWithoutConsuming() {
			p.currentToken = p.sc.current
			if is(p.currentToken, tError) {
				throw(semanticErr(p.currentToken.start, p.currentToken.end, p.currentToken.value))
			}
		}
		if p.state == psFlowMappingKey && !is(p.sc.current, tFlowMappingEnd) && p.sc.MoveNextWithoutConsuming() {
			p.currentToken = p.sc.current
			if p.currentToken != nil && p.currentToken.kind != tFlowEntry && p.currentToken.kind != tFlowMappingEnd {
				throw(semanticErr(p.currentToken.start, p.currentToken.end, "While parsing a flow mapping, did not find expected ',' or '}'."))
			}
		}
		return ev
	}
	if t.kind == tFlowSequenceStart {
		p.state = psFlowSequenceFirstEntry
		return &event{kind: evSequenceStart, anchor: anchor, tag: tag, start: start, end: t.end}
	}
	if t.kind == tFlowMappingStart {
		p.state = psFlowMappingFirstKey
		return &event{kind: evMappingStart, anchor: anchor, tag: tag, start: start, end: t.end}
	}
	if isBlock {
		if t.kind == tBlockSequenceStart {
			p.state = psBlockSequenceFirstEntry
			return &event{kind: evSequenceStart, anchor: anchor, tag: tag, start: start, end: t.end}
		}
		if t.kind == tBlockMappingStart {
			p.state = psBlockMappingFirstKey
			return &event{kind: evMappingStart, anchor: anchor, tag: tag, start: start, end: t.end}
		}
	}
	if anchor != "" || tag != nil {
		p.state = p.popState()
		return &event{kind: evScalar, anchor: anchor, tag: tag, style: StylePlain, start: start, end: t.end}
	}
	throw(semanticErr(t.start, t.end, "While parsing a node, did not find expected node content."))
	return nil
}

func (p *parser) parseDocumentEnd() *event {
	t := p.getCurrentToken()
	if t == nil {
		throw(semanticErr(emptyMark, emptyMark, "Reached the end of the stream while parsing a document end"))
	}
	isImplicit := true
	start := t.start
	end := start
	if t.kind == tDocumentEnd {
		end = t.end
		p.skip()
		isImplicit = false
	} else if !is(p.currentToken, tStreamEnd) && !is(p.currentToken, tDocumentStart) && !is(p.currentToken, tFlowSequenceEnd) && !is(p.currentToken, tVersionDirective) &&
		(p.Current == nil || p.Current.kind != evScalar || !is(p.currentToken, tError)) {
		throw(semanticErr(start, end, "Did not find expected <document end>."))
	}
	_ = isImplicit
	if p.version != nil && p.version.major == 1 && p.version.minor > 1 {
		p.version = nil
	}
	p.state = psDocumentStart
	return &event{kind: evDocumentEnd, start: start, end: end}
}

func (p *parser) parseBlockSequenceEntry(isFirst bool) *event {
	if isFirst {
		p.getCurrentToken()
		p.skip()
	}
	t := p.getCurrentToken()
	if is(t, tBlockEntry) {
		pos := t.end
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tBlockEntry) && !is(t, tBlockEnd) {
			p.pushState(psBlockSequenceEntry)
			return p.parseNode(true, false)
		}
		p.state = psBlockSequenceEntry
		return emptyScalar(pos)
	}
	if is(t, tBlockEnd) {
		p.state = p.popState()
		ev := &event{kind: evSequenceEnd, start: t.start, end: t.end}
		p.skip()
		return ev
	}
	throw(semanticErr(startOf(t), endOf(t), "While parsing a block collection, did not find expected '-' indicator."))
	return nil
}

func (p *parser) parseIndentlessSequenceEntry() *event {
	t := p.getCurrentToken()
	if is(t, tBlockEntry) {
		pos := t.end
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tBlockEntry) && !is(t, tKey) && !is(t, tValue) && !is(t, tBlockEnd) {
			p.pushState(psIndentlessSequenceEntry)
			return p.parseNode(true, false)
		}
		p.state = psIndentlessSequenceEntry
		return emptyScalar(pos)
	}
	p.state = p.popState()
	return &event{kind: evSequenceEnd, start: startOf(t), end: endOf(t)}
}

func (p *parser) parseBlockMappingKey(isFirst bool) *event {
	if isFirst {
		p.getCurrentToken()
		p.skip()
	}
	t := p.getCurrentToken()
	if is(t, tKey) {
		pos := t.end
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tKey) && !is(t, tValue) && !is(t, tBlockEnd) {
			p.pushState(psBlockMappingValue)
			return p.parseNode(true, true)
		}
		p.state = psBlockMappingValue
		return emptyScalar(pos)
	}
	if is(t, tValue) {
		p.skip()
		return emptyScalar(t.end)
	}
	if is(t, tAlias) {
		p.skip()
		return &event{kind: evAlias, anchor: t.value, start: t.start, end: t.end}
	}
	if is(t, tBlockEnd) {
		p.state = p.popState()
		ev := &event{kind: evMappingEnd, start: t.start, end: t.end}
		p.skip()
		return ev
	}
	if e := p.getCurrentToken(); is(e, tError) {
		throw(syntaxErr(e.start, e.end, e.value))
	}
	throw(semanticErr(startOf(t), endOf(t), "While parsing a block mapping, did not find expected key."))
	return nil
}

func (p *parser) parseBlockMappingValue() *event {
	t := p.getCurrentToken()
	if is(t, tValue) {
		pos := t.end
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tKey) && !is(t, tValue) && !is(t, tBlockEnd) {
			p.pushState(psBlockMappingKey)
			return p.parseNode(true, true)
		}
		p.state = psBlockMappingKey
		return emptyScalar(pos)
	}
	if is(t, tError) {
		throw(semanticErr(t.start, t.end, t.value))
	}
	p.state = psBlockMappingKey
	return emptyScalar(startOf(t))
}

func (p *parser) parseFlowSequenceEntry(isFirst bool) *event {
	if isFirst {
		p.getCurrentToken()
		p.skip()
	}
	t := p.getCurrentToken()
	if !is(t, tFlowSequenceEnd) {
		if !isFirst {
			if !is(t, tFlowEntry) {
				throw(semanticErr(startOf(t), endOf(t), "While parsing a flow sequence, did not find expected ',' or ']'."))
			}
			p.skip()
			t = p.getCurrentToken()
		}
		if is(t, tKey) {
			p.state = psFlowSequenceEntryMappingKey
			ev := &event{kind: evMappingStart, start: emptyMark, end: emptyMark}
			p.skip()
			return ev
		}
		if !is(t, tFlowSequenceEnd) {
			p.pushState(psFlowSequenceEntry)
			return p.parseNode(false, false)
		}
	}
	p.state = p.popState()
	ev := &event{kind: evSequenceEnd, start: startOf(t), end: endOf(t)}
	p.skip()
	return ev
}

func (p *parser) parseFlowSequenceEntryMappingKey() *event {
	t := p.getCurrentToken()
	if !is(t, tValue) && !is(t, tFlowEntry) && !is(t, tFlowSequenceEnd) {
		p.pushState(psFlowSequenceEntryMappingValue)
		return p.parseNode(false, false)
	}
	pos := endOf(t)
	p.skip()
	p.state = psFlowSequenceEntryMappingValue
	return emptyScalar(pos)
}

func (p *parser) parseFlowSequenceEntryMappingValue() *event {
	t := p.getCurrentToken()
	if is(t, tValue) {
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tFlowEntry) && !is(t, tFlowSequenceEnd) {
			p.pushState(psFlowSequenceEntryMappingEnd)
			return p.parseNode(false, false)
		}
	}
	p.state = psFlowSequenceEntryMappingEnd
	return emptyScalar(startOf(t))
}

func (p *parser) parseFlowSequenceEntryMappingEnd() *event {
	p.state = psFlowSequenceEntry
	t := p.getCurrentToken()
	return &event{kind: evMappingEnd, start: startOf(t), end: endOf(t)}
}

func (p *parser) parseFlowMappingKey(isFirst bool) *event {
	if isFirst {
		p.getCurrentToken()
		p.skip()
	}
	t := p.getCurrentToken()
	if !is(t, tFlowMappingEnd) {
		if !isFirst {
			if is(t, tFlowEntry) {
				p.skip()
				t = p.getCurrentToken()
			} else if !is(t, tScalar) {
				throw(semanticErr(startOf(t), endOf(t), "While parsing a flow mapping,  did not find expected ',' or '}'."))
			}
		}
		if is(t, tKey) {
			p.skip()
			t = p.getCurrentToken()
			if !is(t, tValue) && !is(t, tFlowEntry) && !is(t, tFlowMappingEnd) {
				p.pushState(psFlowMappingValue)
				return p.parseNode(false, false)
			}
			p.state = psFlowMappingValue
			return emptyScalar(startOf(t))
		}
		if is(t, tScalar) {
			p.pushState(psFlowMappingValue)
			return p.parseNode(false, false)
		}
		if !is(t, tFlowMappingEnd) {
			p.pushState(psFlowMappingEmptyValue)
			return p.parseNode(false, false)
		}
	}
	p.state = p.popState()
	p.skip()
	return &event{kind: evMappingEnd, start: startOf(t), end: endOf(t)}
}

func (p *parser) parseFlowMappingValue(isEmpty bool) *event {
	t := p.getCurrentToken()
	if !isEmpty && is(t, tValue) {
		p.skip()
		t = p.getCurrentToken()
		if !is(t, tFlowEntry) && !is(t, tFlowMappingEnd) {
			p.pushState(psFlowMappingKey)
			return p.parseNode(false, false)
		}
	}
	p.state = psFlowMappingKey
	if !isEmpty && is(t, tScalar) {
		p.skip()
		return &event{kind: evScalar, value: t.value, style: t.style, start: t.start, end: t.end}
	}
	return emptyScalar(startOf(t))
}

// ---- ParserExtensions ----

// accept is Accept<T> for a predicate on the current event.
func (p *parser) accept() *event {
	if p.Current == nil && !p.MoveNext() {
		throw(dotnet.NewException("EndOfStreamException", "Attempted to read past the end of the stream."))
	}
	return p.Current
}

func (p *parser) acceptKind(k evKind) bool { return p.accept().kind == k }

func (p *parser) acceptNode() *event {
	if e := p.accept(); e.isNode() {
		return e
	}
	return nil
}

func (p *parser) tryConsume(k evKind) (*event, bool) {
	if e := p.accept(); e.kind == k {
		p.MoveNext()
		return e, true
	}
	return nil, false
}

// require is Require<T>; any == true accepts every event (ParsingEvent).
func (p *parser) require(k evKind, any bool) *event {
	e := p.accept()
	if any || e.kind == k {
		return e
	}
	cur := p.Current
	if cur == nil {
		throw(yamlErr("YamlException", emptyMark, emptyMark, "Expected '"+evNames[k]+"', got nothing."))
	}
	throw(yamlErr("YamlException", cur.start, cur.end, "Expected '"+evNames[k]+"', got '"+evNames[cur.kind]+"' (at "+cur.start.String()+")."))
	return nil
}

func (p *parser) consume(k evKind) *event {
	e := p.require(k, false)
	p.MoveNext()
	return e
}

func (p *parser) consumeAny() *event {
	e := p.require(0, true)
	p.MoveNext()
	return e
}

func (p *parser) skipThisAndNestedEvents() {
	depth := 0
	for {
		e := p.consumeAny()
		depth += e.nestingIncrease()
		if depth <= 0 {
			break
		}
	}
}
