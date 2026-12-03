// Package dom implements a small DOM tree and a tolerant HTML parser.
package dom

import (
	"strings"
	"sync/atomic"
)

// NodeType identifies the kind of a Node.
type NodeType int

// The node types.
const (
	DocumentNode NodeType = iota
	ElementNode
	TextNode
	CommentNode
)

// Node is a node of the document tree.
type Node struct {
	Type  NodeType
	Tag   string            // lower-case element name (ElementNode)
	Data  string            // text (TextNode, entities decoded) or comment body
	Attrs map[string]string // lower-case attribute names; never nil for elements

	Parent, FirstChild, LastChild, PrevSibling, NextSibling *Node

	// childPos lazily caches the element-child positions of this node; see
	// ChildPos. InsertBefore and RemoveChild discard it.
	childPos atomic.Pointer[map[*Node]SiblingPos]
}

// SiblingPos holds the 1-based position of an element among its element
// siblings: counted from the start and the end of the parent's children, and
// among siblings with the same tag.
type SiblingPos struct {
	Index, IndexLast, Type, TypeLast int
}

// ChildPos returns the sibling positions of element child c of n. The
// positions of all of n's element children are computed in a single pass on
// first use and cached until n's children change. It is safe for concurrent
// use. ok is false if c is not an element child of n.
func (n *Node) ChildPos(c *Node) (pos SiblingPos, ok bool) {
	mp := n.childPos.Load()
	if mp == nil {
		m := make(map[*Node]SiblingPos)
		counts := map[string]int{}
		total := 0
		for e := n.FirstChild; e != nil; e = e.NextSibling {
			if e.Type != ElementNode {
				continue
			}
			total++
			counts[e.Tag]++
			m[e] = SiblingPos{Index: total, Type: counts[e.Tag]}
		}
		seen := map[string]int{}
		for e := n.FirstChild; e != nil; e = e.NextSibling {
			if e.Type != ElementNode {
				continue
			}
			seen[e.Tag]++
			p := m[e]
			p.IndexLast = total - p.Index + 1
			p.TypeLast = counts[e.Tag] - seen[e.Tag] + 1
			m[e] = p
		}
		n.childPos.CompareAndSwap(nil, &m)
		mp = n.childPos.Load()
	}
	pos, ok = (*mp)[c]
	return
}

// NewElement returns a detached element with the given (lower-cased) tag.
func NewElement(tag string) *Node {
	return &Node{Type: ElementNode, Tag: strings.ToLower(tag), Attrs: map[string]string{}}
}

// NewText returns a detached text node.
func NewText(s string) *Node {
	return &Node{Type: TextNode, Data: s}
}

// Attr returns the value of the named attribute, or "" if absent.
func (n *Node) Attr(name string) string { return n.Attrs[name] }

// HasAttr reports whether the named attribute is present.
func (n *Node) HasAttr(name string) bool {
	_, ok := n.Attrs[name]
	return ok
}

// SetAttr sets an attribute; the name is lower-cased.
func (n *Node) SetAttr(name, value string) {
	if n.Attrs == nil {
		n.Attrs = map[string]string{}
	}
	n.Attrs[strings.ToLower(name)] = value
}

// AppendChild adds c as the last child of n, detaching it from any old parent.
func (n *Node) AppendChild(c *Node) { n.InsertBefore(c, nil) }

// InsertBefore inserts c before ref, which must be a child of n; a nil (or
// foreign) ref appends. c is detached from its old parent first. Inserting n
// or one of its ancestors is a no-op, since it would make the tree a cycle.
func (n *Node) InsertBefore(c, ref *Node) {
	if c == nil || c == n || c == ref || c.isAncestorOf(n) {
		return
	}
	if c.Parent != nil {
		c.Parent.RemoveChild(c)
	}
	if ref != nil && ref.Parent != n {
		ref = nil
	}
	n.childPos.Store(nil)
	c.Parent = n
	c.NextSibling = ref
	if ref == nil {
		c.PrevSibling = n.LastChild
		n.LastChild = c
	} else {
		c.PrevSibling = ref.PrevSibling
		ref.PrevSibling = c
	}
	if c.PrevSibling != nil {
		c.PrevSibling.NextSibling = c
	} else {
		n.FirstChild = c
	}
}

// isAncestorOf reports whether n is a proper ancestor of d.
func (n *Node) isAncestorOf(d *Node) bool {
	if n.FirstChild == nil { // only a node with children can be an ancestor
		return false
	}
	for a := d.Parent; a != nil; a = a.Parent {
		if a == n {
			return true
		}
	}
	return false
}

// RemoveChild detaches c from n. It is a no-op if c is not a child of n.
func (n *Node) RemoveChild(c *Node) {
	if c == nil || c.Parent != n {
		return
	}
	n.childPos.Store(nil)
	if c.PrevSibling != nil {
		c.PrevSibling.NextSibling = c.NextSibling
	} else {
		n.FirstChild = c.NextSibling
	}
	if c.NextSibling != nil {
		c.NextSibling.PrevSibling = c.PrevSibling
	} else {
		n.LastChild = c.PrevSibling
	}
	c.Parent, c.PrevSibling, c.NextSibling = nil, nil, nil
}

// Children returns all child nodes in order.
func (n *Node) Children() []*Node {
	var out []*Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, c)
	}
	return out
}

// Text returns the concatenated text of n and its descendants.
func (n *Node) Text() string {
	if n.Type == TextNode {
		return n.Data
	}
	var b strings.Builder
	n.Walk(func(c *Node) bool {
		if c.Type == TextNode {
			b.WriteString(c.Data)
		}
		return true
	})
	return b.String()
}

// Find returns the first descendant element with the given tag in document
// order, or nil.
func (n *Node) Find(tag string) *Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == ElementNode && c.Tag == tag {
			return c
		}
		if f := c.Find(tag); f != nil {
			return f
		}
	}
	return nil
}

// FindAll returns every descendant element with the given tag in document
// order.
func (n *Node) FindAll(tag string) []*Node {
	var out []*Node
	n.Walk(func(c *Node) bool {
		if c != n && c.Type == ElementNode && c.Tag == tag {
			out = append(out, c)
		}
		return true
	})
	return out
}

// Walk visits n and its descendants in pre-order. Returning false from fn
// skips the children of the node just visited.
func (n *Node) Walk(fn func(*Node) bool) {
	if !fn(n) {
		return
	}
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling // fn may detach c
		c.Walk(fn)
		c = next
	}
}

// ID returns the id attribute.
func (n *Node) ID() string { return n.Attrs["id"] }

// Classes returns the whitespace-separated class names.
func (n *Node) Classes() []string { return strings.Fields(n.Attrs["class"]) }

// HasClass reports whether c is one of the element's class names.
func (n *Node) HasClass(c string) bool {
	if c == "" {
		return false
	}
	s := n.Attrs["class"]
	for len(s) >= len(c) {
		i := 0
		for i < len(s) && !isSpace(s[i]) {
			i++
		}
		if s[:i] == c {
			return true
		}
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		s = s[i:]
	}
	return false
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}
