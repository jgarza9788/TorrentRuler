package yamlx

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// A port of YamlDotNet 16's Emitter for the events its Serializer produces for plain object
// graphs: an implicit document holding mappings, sequences and implicitly-typed scalars, with
// no anchors, explicit tags or comments. Settings are EmitterSettings.Default (indent 2,
// unlimited width, max simple key 1024, indentless sequences, "\n" newlines, non-BMP characters
// escaped as \UXXXXXXXX), writing to a StringWriter (a Unicode encoding).

// EmitKind is the type of an emitter event.
type EmitKind int

const (
	EStreamStart EmitKind = iota
	EStreamEnd
	EDocumentStart
	EDocumentEnd
	EMappingStart
	EMappingEnd
	ESequenceStart
	ESequenceEnd
	EScalar
)

// EmitEvent is a ParsingEvent passed to Emitter.Emit.
type EmitEvent struct {
	Kind EmitKind
	// Scalars:
	Value   string
	NullTag bool        // tag:yaml.org,2002:null
	Style   ScalarStyle // ScalarStyle.Any or Plain (TypeAssigningEventEmitter's choices)
	// Collections:
	Flow bool
}

type emitterState int

const (
	esStreamStart emitterState = iota
	esStreamEnd
	esFirstDocumentStart
	esDocumentStart
	esDocumentContent
	esDocumentEnd
	esFlowSequenceFirstItem
	esFlowSequenceItem
	esFlowMappingFirstKey
	esFlowMappingKey
	esFlowMappingSimpleValue
	esFlowMappingValue
	esBlockSequenceFirstItem
	esBlockSequenceItem
	esBlockMappingFirstKey
	esBlockMappingKey
	esBlockMappingSimpleValue
	esBlockMappingValue
)

const (
	bestIndent         = 2
	bestWidth          = 2147483647
	maxSimpleKeyLength = 1024
)

type scalarData struct {
	value                                                                 []uint16
	isMultiline, flowPlain, blockPlain, singleQuoted, blockAllowed, hasSQ bool
	style                                                                 ScalarStyle
}

// Emitter writes YAML text.
type Emitter struct {
	out                       []uint16
	state                     emitterState
	states                    []emitterState
	events                    []EmitEvent
	indents                   []int
	indent, flowLevel, column int
	mappingCtx, simpleKeyCtx  bool
	isWhitespace, isIndent    bool
	sd                        scalarData
}

// String is the text written so far.
func (e *Emitter) String() string { return string(utf16.Decode(e.out)) }

// Emit queues an event and processes whatever can be decided.
func (e *Emitter) Emit(ev EmitEvent) {
	e.events = append(e.events, ev)
	for !e.needMoreEvents() {
		ev := e.events[0]
		e.analyzeEvent(ev)
		e.stateMachine(ev)
		e.events = e.events[1:]
	}
}

func (e *Emitter) needMoreEvents() bool {
	if len(e.events) == 0 {
		return true
	}
	var n int
	switch e.events[0].Kind {
	case EDocumentStart:
		n = 1
	case ESequenceStart:
		n = 2
	case EMappingStart:
		n = 3
	default:
		return false
	}
	if len(e.events) > n {
		return false
	}
	level := 0
	for _, ev := range e.events {
		switch ev.Kind {
		case EDocumentStart, ESequenceStart, EMappingStart:
			level++
		case EDocumentEnd, ESequenceEnd, EMappingEnd:
			level--
		}
		if level == 0 {
			return false
		}
	}
	return true
}

func (e *Emitter) analyzeEvent(ev EmitEvent) {
	if ev.Kind == EScalar {
		e.analyzeScalar(ev)
	}
}

func isPrintable16(c uint16) bool {
	switch {
	case c == '\t', c == '\n', c == '\r', c >= 0x20 && c <= 0x7E, c == 0x85:
		return true
	case c >= 0xA0 && c <= 0xD7FF:
		return true
	case c >= 0xE000 && c <= 0xFFFD:
		return true
	}
	return false
}

func isBreak16(c uint16) bool {
	return c == '\r' || c == '\n' || c == 0x85 || c == 0x2028 || c == 0x2029
}

func in16(c uint16, set string) bool {
	for _, r := range set {
		if uint16(r) == c {
			return true
		}
	}
	return false
}

func (e *Emitter) analyzeScalar(ev EmitEvent) {
	v := utf16.Encode([]rune(ev.Value))
	sd := &e.sd
	sd.value = v
	if len(v) == 0 {
		if ev.NullTag {
			*sd = scalarData{value: v, blockPlain: true}
		} else {
			*sd = scalarData{value: v, singleQuoted: true}
		}
		return
	}
	peek := func(i int) uint16 {
		if i < len(v) {
			return v[i]
		}
		return 0
	}
	whiteBreakOrZero := func(i int) bool {
		c := peek(i)
		return c == ' ' || c == '\t' || isBreak16(c) || c == 0
	}
	flowInd, blockInd := false, false
	if strings.HasPrefix(ev.Value, "---") || strings.HasPrefix(ev.Value, "...") {
		flowInd, blockInd = true, true
	}
	precededByWS := true
	followedByWS := whiteBreakOrZero(1)
	leadingSpace, leadingBreak, trailingSpace, trailingBreak := false, false, false, false
	breakSpace, spaceBreak, prevSpace, prevBreak := false, false, false, false
	previousSpaceAfterBreak, specialChars := false, false
	hasSQ, lineBreaks, spaceAfterBreakBeforeBreak, leadingQuote := false, false, false, false
	first := true
	for pos := 0; pos < len(v); pos++ {
		c := v[pos]
		if first {
			if in16(c, "#,[]{}&*!|>\"%@`'") {
				flowInd, blockInd = true, true
				leadingQuote = c == '\''
				hasSQ = hasSQ || c == '\''
			}
			if c == '?' || c == ':' {
				flowInd = true
				if followedByWS {
					blockInd = true
				}
			}
			if c == '-' && followedByWS {
				flowInd, blockInd = true, true
			}
		} else {
			if in16(c, ",?[]{}") {
				flowInd = true
			}
			if c == ':' {
				flowInd = true
				if followedByWS {
					blockInd = true
				}
			}
			if c == '#' && precededByWS {
				flowInd, blockInd = true, true
			}
			hasSQ = hasSQ || c == '\''
		}
		if !specialChars && !isPrintable16(c) {
			specialChars = true
		}
		if isBreak16(c) {
			lineBreaks = true
		}
		if c == ' ' {
			if first {
				leadingSpace = true
			}
			if pos >= len(v)-1 {
				trailingSpace = true
			}
			if prevBreak {
				breakSpace = true
				previousSpaceAfterBreak = true
			}
			prevSpace, prevBreak = true, false
		} else if isBreak16(c) {
			if first {
				leadingBreak = true
			}
			if pos >= len(v)-1 {
				trailingBreak = true
			}
			if prevSpace {
				spaceBreak = true
			}
			if previousSpaceAfterBreak {
				spaceAfterBreakBeforeBreak = true
			}
			prevSpace, prevBreak = false, true
		} else {
			prevSpace, prevBreak, previousSpaceAfterBreak = false, false, false
		}
		precededByWS = whiteBreakOrZero(pos)
		if pos+1 < len(v) {
			followedByWS = whiteBreakOrZero(pos + 2)
		}
		first = false
	}
	sd.flowPlain, sd.blockPlain, sd.singleQuoted, sd.blockAllowed = true, true, true, true
	if leadingSpace || leadingBreak || trailingSpace || trailingBreak || leadingQuote {
		sd.flowPlain, sd.blockPlain = false, false
	}
	if trailingSpace {
		sd.blockAllowed = false
	}
	if breakSpace {
		sd.flowPlain, sd.blockPlain, sd.singleQuoted = false, false, false
	}
	if spaceBreak || specialChars {
		sd.flowPlain, sd.blockPlain, sd.singleQuoted = false, false, false
	}
	if spaceAfterBreakBeforeBreak {
		sd.blockAllowed = false
	}
	sd.isMultiline = lineBreaks
	if lineBreaks {
		sd.flowPlain, sd.blockPlain = false, false
	}
	if flowInd {
		sd.flowPlain = false
	}
	if blockInd {
		sd.blockPlain = false
	}
	sd.hasSQ = hasSQ
}

func (e *Emitter) push(s emitterState) { e.states = append(e.states, s) }
func (e *Emitter) pop() emitterState {
	s := e.states[len(e.states)-1]
	e.states = e.states[:len(e.states)-1]
	return s
}
func (e *Emitter) popIndent() {
	e.indent = e.indents[len(e.indents)-1]
	e.indents = e.indents[:len(e.indents)-1]
}

func (e *Emitter) stateMachine(ev EmitEvent) {
	switch e.state {
	case esStreamStart:
		e.indent, e.column, e.isWhitespace, e.isIndent = -1, 0, true, true
		e.state = esFirstDocumentStart
	case esFirstDocumentStart, esDocumentStart:
		if ev.Kind == EDocumentStart {
			implicit := e.state == esFirstDocumentStart
			if e.checkEmptyDocument() {
				implicit = false
			}
			if !implicit {
				e.writeIndent()
				e.writeIndicator("---", true, false, false)
			}
			e.state = esDocumentContent
		} else {
			e.state = esStreamEnd
		}
	case esDocumentContent:
		e.push(esDocumentEnd)
		e.emitNode(ev, false, false)
	case esDocumentEnd:
		e.writeIndent()
		e.state = esDocumentStart
	case esFlowSequenceFirstItem, esFlowSequenceItem:
		e.emitFlowSequenceItem(ev, e.state == esFlowSequenceFirstItem)
	case esFlowMappingFirstKey, esFlowMappingKey:
		e.emitFlowMappingKey(ev, e.state == esFlowMappingFirstKey)
	case esFlowMappingSimpleValue, esFlowMappingValue:
		e.emitFlowMappingValue(ev, e.state == esFlowMappingSimpleValue)
	case esBlockSequenceFirstItem, esBlockSequenceItem:
		e.emitBlockSequenceItem(ev, e.state == esBlockSequenceFirstItem)
	case esBlockMappingFirstKey, esBlockMappingKey:
		e.emitBlockMappingKey(ev, e.state == esBlockMappingFirstKey)
	case esBlockMappingSimpleValue, esBlockMappingValue:
		e.emitBlockMappingValue(ev, e.state == esBlockMappingSimpleValue)
	}
}

func (e *Emitter) checkEmptyDocument() bool {
	if len(e.events) >= 2 && e.events[1].Kind == EScalar {
		return e.events[1].Value == ""
	}
	return false
}

func (e *Emitter) emitNode(ev EmitEvent, isMapping, isSimpleKey bool) {
	e.mappingCtx, e.simpleKeyCtx = isMapping, isSimpleKey
	switch ev.Kind {
	case EScalar:
		e.selectScalarStyle(ev)
		e.increaseIndent(true, false)
		e.processScalar()
		e.popIndent()
		e.state = e.pop()
	case ESequenceStart:
		if e.flowLevel != 0 || ev.Flow || e.checkEmpty(ESequenceStart, ESequenceEnd) {
			e.state = esFlowSequenceFirstItem
		} else {
			e.state = esBlockSequenceFirstItem
		}
	case EMappingStart:
		if e.flowLevel != 0 || ev.Flow || e.checkEmpty(EMappingStart, EMappingEnd) {
			e.state = esFlowMappingFirstKey
		} else {
			e.state = esBlockMappingFirstKey
		}
	default:
		panic("yamlx emitter: unexpected event")
	}
}

func (e *Emitter) checkEmpty(start, end EmitKind) bool {
	return len(e.events) >= 2 && e.events[0].Kind == start && e.events[1].Kind == end
}

func (e *Emitter) selectScalarStyle(ev EmitEvent) {
	style := ev.Style
	sd := &e.sd
	if style == StyleAny {
		if sd.isMultiline {
			style = StyleFolded
		} else {
			style = StylePlain
		}
	}
	if e.simpleKeyCtx && sd.isMultiline {
		style = StyleDoubleQuoted
	}
	if style == StylePlain {
		if (e.flowLevel != 0 && !sd.flowPlain) || (e.flowLevel == 0 && !sd.blockPlain) {
			if sd.singleQuoted && !sd.hasSQ {
				style = StyleSingleQuoted
			} else {
				style = StyleDoubleQuoted
			}
		}
		if len(sd.value) == 0 && (e.flowLevel != 0 || e.simpleKeyCtx) {
			style = StyleSingleQuoted
		}
	}
	if style == StyleSingleQuoted && !sd.singleQuoted {
		style = StyleDoubleQuoted
	}
	if (style == StyleLiteral || style == StyleFolded) && (!sd.blockAllowed || e.flowLevel != 0 || e.simpleKeyCtx) {
		style = StyleDoubleQuoted
	}
	sd.style = style
}

func (e *Emitter) processScalar() {
	v := e.sd.value
	switch e.sd.style {
	case StylePlain:
		e.writePlain(v, !e.simpleKeyCtx)
	case StyleSingleQuoted:
		e.writeSingleQuoted(v, !e.simpleKeyCtx)
	case StyleDoubleQuoted:
		e.writeDoubleQuoted(v, !e.simpleKeyCtx)
	case StyleLiteral:
		e.writeLiteral(v)
	case StyleFolded:
		e.writeFolded(v)
	}
}

func breakChar16(c uint16) (uint16, bool) {
	switch c {
	case '\n', '\r', 0x85:
		return '\n', true
	case 0x2028, 0x2029:
		return c, true
	}
	return 0, false
}

func (e *Emitter) writePlain(v []uint16, allowBreaks bool) {
	if !e.isWhitespace {
		e.write(' ')
	}
	spaces, breaks := false, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == ' ' {
			if allowBreaks && !spaces && e.column > bestWidth && i+1 < len(v) && v[i+1] != ' ' {
				e.writeIndent()
			} else {
				e.write(c)
			}
			spaces = true
			continue
		}
		if bc, ok := breakChar16(c); ok {
			if !breaks && c == '\n' {
				e.writeBreak('\n')
			}
			e.writeBreak(bc)
			e.isIndent = true
			breaks = true
			continue
		}
		if breaks {
			e.writeIndent()
		}
		e.write(c)
		e.isIndent, spaces, breaks = false, false, false
	}
	e.isWhitespace, e.isIndent = false, false
}

func (e *Emitter) writeSingleQuoted(v []uint16, allowBreaks bool) {
	e.writeIndicator("'", true, false, false)
	spaces, breaks := false, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == ' ' {
			if allowBreaks && !spaces && e.column > bestWidth && i != 0 && i+1 < len(v) && v[i+1] != ' ' {
				e.writeIndent()
			} else {
				e.write(c)
			}
			spaces = true
			continue
		}
		if bc, ok := breakChar16(c); ok {
			if !breaks && c == '\n' {
				e.writeBreak('\n')
			}
			e.writeBreak(bc)
			e.isIndent = true
			breaks = true
			continue
		}
		if breaks {
			e.writeIndent()
		}
		if c == '\'' {
			e.write(c)
		}
		e.write(c)
		e.isIndent, spaces, breaks = false, false, false
	}
	e.writeIndicator("'", false, false, false)
	e.isWhitespace, e.isIndent = false, false
}

func hex16(n int, width int) string {
	s := strings.ToUpper(strconv.FormatInt(int64(n), 16))
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func (e *Emitter) writeDoubleQuoted(v []uint16, allowBreaks bool) {
	e.writeIndicator("\"", true, false, false)
	spaces := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		_, isBr := breakChar16(c)
		if isPrintable16(c) && !isBr && c != '"' && c != '\\' {
			if c == ' ' {
				if allowBreaks && !spaces && e.column > bestWidth && i > 0 && i+1 < len(v) {
					e.writeIndent()
					if v[i+1] == ' ' {
						e.write('\\')
					}
				} else {
					e.write(c)
				}
				spaces = true
				continue
			}
			e.write(c)
			spaces = false
			continue
		}
		e.write('\\')
		switch c {
		case 0:
			e.write('0')
		case 7:
			e.write('a')
		case 8:
			e.write('b')
		case '\t':
			e.write('t')
		case '\n':
			e.write('n')
		case 11:
			e.write('v')
		case 12:
			e.write('f')
		case '\r':
			e.write('r')
		case 0x1B:
			e.write('e')
		case '"':
			e.write('"')
		case '\\':
			e.write('\\')
		case 0x85:
			e.write('N')
		case 0xA0:
			e.write('_')
		case 0x2028:
			e.write('L')
		case 0x2029:
			e.write('P')
		default:
			switch {
			case c <= 0xFF:
				e.writeStr("x" + hex16(int(c), 2))
			case c >= 0xD800 && c <= 0xDBFF:
				if i+1 >= len(v) || v[i+1] < 0xDC00 || v[i+1] > 0xDFFF {
					panic(syntaxErr(emptyMark, emptyMark, "While writing a quoted scalar, found an orphaned high surrogate."))
				}
				r := utf16.DecodeRune(rune(c), rune(v[i+1]))
				e.writeStr("U" + hex16(int(r), 8))
				i++
			default:
				e.writeStr("u" + hex16(int(c), 4))
			}
		}
		spaces = false
	}
	e.writeIndicator("\"", false, false, false)
	e.isWhitespace, e.isIndent = false, false
}

func (e *Emitter) writeBlockScalarHints(v []uint16) {
	if len(v) > 0 && (v[0] == ' ' || isBreak16(v[0])) {
		e.writeIndicator(strconv.Itoa(bestIndent), false, false, false)
	}
	// CharacterAnalyzer.IsBreak(offset) peeks at Position+offset; Position is 0 here.
	at := func(i int) uint16 {
		if i >= 0 && i < len(v) {
			return v[i]
		}
		return 0
	}
	hint := ""
	if len(v) == 0 || !isBreak16(at(len(v)-1)) {
		hint = "-"
	} else if len(v) >= 2 && isBreak16(at(len(v)-2)) {
		hint = "+"
	}
	if hint != "" {
		e.writeIndicator(hint, false, false, false)
	}
}

func (e *Emitter) writeLiteral(v []uint16) {
	breaks := true
	e.writeIndicator("|", true, false, false)
	e.writeBlockScalarHints(v)
	e.writeBreak('\n')
	e.isIndent, e.isWhitespace = true, true
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '\r' && i+1 < len(v) && v[i+1] == '\n' {
			continue
		}
		if bc, ok := breakChar16(c); ok {
			e.writeBreak(bc)
			e.isIndent = true
			breaks = true
			continue
		}
		if breaks {
			e.writeIndent()
		}
		e.write(c)
		e.isIndent, breaks = false, false
	}
}

func (e *Emitter) writeFolded(v []uint16) {
	breaks, leadingSpaces := true, true
	e.writeIndicator(">", true, false, false)
	e.writeBlockScalarHints(v)
	e.writeBreak('\n')
	e.isIndent, e.isWhitespace = true, true
	for i := 0; i < len(v); i++ {
		c := v[i]
		if bc, ok := breakChar16(c); ok {
			if c == '\r' && i+1 < len(v) && v[i+1] == '\n' {
				continue
			}
			if !breaks && !leadingSpaces && bc == '\n' {
				j := 0
				for i+j < len(v) && isBreak16(v[i+j]) {
					j++
				}
				if i+j < len(v) && v[i+j] != ' ' && v[i+j] != '\t' && !isBreak16(v[i+j]) {
					e.writeBreak('\n')
				}
			}
			e.writeBreak(bc)
			e.isIndent = true
			breaks = true
		} else {
			if breaks {
				e.writeIndent()
				leadingSpaces = c == ' ' || c == '\t'
			}
			if !breaks && c == ' ' && i+1 < len(v) && v[i+1] != ' ' && e.column > bestWidth {
				e.writeIndent()
			} else {
				e.write(c)
			}
			e.isIndent, breaks = false, false
		}
	}
}

func (e *Emitter) emitFlowSequenceItem(ev EmitEvent, first bool) {
	if first {
		e.writeIndicator("[", true, true, false)
		e.increaseIndent(true, false)
		e.flowLevel++
	}
	if ev.Kind == ESequenceEnd {
		e.flowLevel--
		e.popIndent()
		e.writeIndicator("]", false, false, false)
		e.state = e.pop()
		return
	}
	if !first {
		e.writeIndicator(",", false, false, false)
	}
	if e.column > bestWidth {
		e.writeIndent()
	}
	e.push(esFlowSequenceItem)
	e.emitNode(ev, false, false)
}

func (e *Emitter) emitFlowMappingKey(ev EmitEvent, first bool) {
	if first {
		e.writeIndicator("{", true, true, false)
		e.increaseIndent(true, false)
		e.flowLevel++
	}
	if ev.Kind == EMappingEnd {
		e.flowLevel--
		e.popIndent()
		e.writeIndicator("}", false, false, false)
		e.state = e.pop()
		return
	}
	if !first {
		e.writeIndicator(",", false, false, false)
	}
	if e.column > bestWidth {
		e.writeIndent()
	}
	if e.checkSimpleKey() {
		e.push(esFlowMappingSimpleValue)
		e.emitNode(ev, true, true)
	} else {
		e.writeIndicator("?", true, false, false)
		e.push(esFlowMappingValue)
		e.emitNode(ev, true, false)
	}
}

func (e *Emitter) emitFlowMappingValue(ev EmitEvent, simple bool) {
	if simple {
		e.writeIndicator(":", false, false, false)
	} else {
		if e.column > bestWidth {
			e.writeIndent()
		}
		e.writeIndicator(":", true, false, false)
	}
	e.push(esFlowMappingKey)
	e.emitNode(ev, true, false)
}

func (e *Emitter) emitBlockSequenceItem(ev EmitEvent, first bool) {
	if first {
		e.increaseIndent(false, e.mappingCtx && !e.isIndent)
	}
	if ev.Kind == ESequenceEnd {
		e.popIndent()
		e.state = e.pop()
		return
	}
	e.writeIndent()
	e.writeIndicator("-", true, false, true)
	e.push(esBlockSequenceItem)
	e.emitNode(ev, false, false)
}

func (e *Emitter) emitBlockMappingKey(ev EmitEvent, first bool) {
	if first {
		e.increaseIndent(false, false)
	}
	if ev.Kind == EMappingEnd {
		e.popIndent()
		e.state = e.pop()
		return
	}
	e.writeIndent()
	if e.checkSimpleKey() {
		e.push(esBlockMappingSimpleValue)
		e.emitNode(ev, true, true)
		e.writeIndicator(":", false, false, false)
	} else {
		e.writeIndicator("?", true, false, true)
		e.push(esBlockMappingValue)
		e.emitNode(ev, true, false)
	}
}

func (e *Emitter) emitBlockMappingValue(ev EmitEvent, simple bool) {
	if !simple {
		e.writeIndent()
		e.writeIndicator(":", true, false, true)
	}
	e.push(esBlockMappingKey)
	e.emitNode(ev, true, false)
}

func (e *Emitter) increaseIndent(flow, indentless bool) {
	e.indents = append(e.indents, e.indent)
	if e.indent < 0 {
		if flow {
			e.indent = bestIndent
		} else {
			e.indent = 0
		}
	} else if !indentless { // forceIndentLess: sequences are not indented
		e.indent += bestIndent
	}
}

func (e *Emitter) checkSimpleKey() bool {
	if len(e.events) < 1 {
		return false
	}
	var n int
	switch e.events[0].Kind {
	case EScalar:
		if e.sd.isMultiline {
			return false
		}
		n = len(e.sd.value)
	case ESequenceStart, EMappingStart:
		// YamlDotNet checks for an empty *sequence* in both cases.
		if !e.checkEmpty(ESequenceStart, ESequenceEnd) {
			return false
		}
	default:
		return false
	}
	return n <= maxSimpleKeyLength
}

func (e *Emitter) writeIndicator(ind string, needWhitespace, whitespace, indentation bool) {
	if needWhitespace && !e.isWhitespace {
		e.write(' ')
	}
	e.writeStr(ind)
	e.isWhitespace = whitespace
	e.isIndent = e.isIndent && indentation
}

func (e *Emitter) writeIndent() {
	n := e.indent
	if n < 0 {
		n = 0
	}
	if !e.isIndent || e.column > n || (e.column == n && !e.isWhitespace) {
		e.writeBreak('\n')
	}
	for e.column < n {
		e.write(' ')
	}
	e.isWhitespace, e.isIndent = true, true
}

func (e *Emitter) write(c uint16) {
	e.out = append(e.out, c)
	e.column++
}

func (e *Emitter) writeStr(s string) {
	u := utf16.Encode([]rune(s))
	e.out = append(e.out, u...)
	e.column += len(u)
}

func (e *Emitter) writeBreak(c uint16) {
	e.out = append(e.out, c)
	e.column = 0
}
