package dataprotect

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// xnode is a minimal XElement tree, enough to render XElement.ToString() for log messages.
type xnode struct {
	name     string // qualified as written (prefix:local)
	attrs    []string
	children []any // *xnode, xtext, xcomment
}

type (
	xtext    string
	xcomment string
)

var (
	xmlTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	xmlAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "\t", "&#x9;", "\n", "&#xA;", "\r", "&#xD;")
)

// parseXElement loads the root element like XElement.Load (whitespace-only text dropped);
// RawToken keeps prefixes as written.
func parseXElement(data []byte) *xnode {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	var stack []*xnode
	var root *xnode
	for {
		tok, err := dec.RawToken()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{name: t.Name.Local}
			if t.Name.Space != "" {
				n.name = t.Name.Space + ":" + t.Name.Local // RawToken keeps the prefix in Space
			}
			for _, a := range t.Attr {
				name := a.Name.Local
				if a.Name.Space != "" {
					name = a.Name.Space + ":" + a.Name.Local
				}
				n.attrs = append(n.attrs, name+"=\""+xmlAttrEscaper.Replace(a.Value)+"\"")
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 && strings.Trim(string(t), " \t\r\n") != "" {
				p := stack[len(stack)-1]
				if n := len(p.children); n > 0 {
					if prev, ok := p.children[n-1].(xtext); ok {
						p.children[n-1] = prev + xtext(t)
						continue
					}
				}
				p.children = append(p.children, xtext(t))
			}
		case xml.Comment:
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, xcomment(t))
			}
		}
	}
	return root
}

// String renders like XElement.ToString(): two-space indentation, except inside mixed content.
func (n *xnode) String() string {
	var b strings.Builder
	n.write(&b, 0, true)
	return b.String()
}

func (n *xnode) write(b *strings.Builder, depth int, indent bool) {
	b.WriteString("<" + n.name)
	for _, a := range n.attrs {
		b.WriteString(" " + a)
	}
	if len(n.children) == 0 {
		b.WriteString(" />")
		return
	}
	b.WriteString(">")
	mixed := false
	for _, c := range n.children {
		if _, ok := c.(xtext); ok {
			mixed = true
		}
	}
	childIndent := indent && !mixed
	for _, c := range n.children {
		if childIndent {
			b.WriteString("\n" + strings.Repeat("  ", depth+1))
		}
		switch c := c.(type) {
		case *xnode:
			c.write(b, depth+1, childIndent)
		case xtext:
			b.WriteString(xmlTextEscaper.Replace(string(c)))
		case xcomment:
			b.WriteString("<!--" + string(c) + "-->")
		}
	}
	if childIndent {
		b.WriteString("\n" + strings.Repeat("  ", depth))
	}
	b.WriteString("</" + n.name + ">")
}
