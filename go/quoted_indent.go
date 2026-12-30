package forms

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// yaml.v3 folds a quoted scalar over any following line. The Rust reader (saphyr) refuses a line that is indented less than the block holding the scalar
// asks, and so does this check, so that both answer alike (#188). The column asked for is the reader's: one past the key of a block mapping, the column of
// the `-` of a sequence entry (one past it when the value does not start on that line, or is a flow collection), nothing at the root, and inside a flow
// collection that of the collection until a plain scalar in it, one less after.

// quotedScope is what holds a node: the column of the block (-1 at the root), whether a continuation has to be one past it, and whether that is inside a
// flow collection.
type quotedScope struct {
	column int
	past   bool
	flow   *flowScope
}

// flowScope is what a flow collection and everything in it share: whether a plain scalar has been met in it, in document order.
type flowScope struct{ plainSeen bool }

// required is the first column at which a following line of a quoted scalar in this scope may start.
func (s quotedScope) required() int {
	past := s.past
	if s.flow != nil && s.flow.plainSeen {
		past = false
	}
	if past {
		return s.column + 1
	}
	return s.column
}

// checkQuotedIndent walks the tree in document order.
func checkQuotedIndent(n *yaml.Node, t *table, s quotedScope) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch {
		case n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0:
			return continuation(t.body[t.pos(n.Line, n.Column).Offset-t.bomLen:], s.required(), s.flow != nil)
		case s.flow != nil && n.Style == 0 && n.Value != "":
			s.flow.plainSeen = true
		}
	case yaml.MappingNode, yaml.SequenceNode:
		if s.flow == nil && n.Style&yaml.FlowStyle != 0 && s.column >= 0 {
			s.flow = &flowScope{}
		}
		for i, c := range n.Content {
			inner := s
			if s.flow == nil && n.Style&yaml.FlowStyle == 0 {
				inner = blockChild(n, i, t)
			}
			if err := checkQuotedIndent(c, t, inner); err != nil {
				return err
			}
		}
	}
	return nil
}

// blockChild is the scope of the i-th content node of a block collection.
func blockChild(n *yaml.Node, i int, t *table) quotedScope {
	c := n.Content[i]
	if n.Kind == yaml.MappingNode {
		key := n.Content[i-i%2]
		column := key.Column - 1
		// the emitter's explicit key: the block is at the `?`
		if strings.HasSuffix(t.before(key), "? ") {
			column -= 2
		}
		return quotedScope{column: column, past: i%2 == 1}
	}
	sameLine := strings.HasSuffix(strings.TrimRight(t.before(c), " "), "-")
	return quotedScope{column: n.Column - 1, past: !sameLine || c.Style&yaml.FlowStyle != 0}
}

// before is the text of the line of n in front of it.
func (t *table) before(n *yaml.Node) string {
	at := t.pos(n.Line, n.Column).Offset - t.bomLen
	return t.body[strings.LastIndexAny(t.body[:at], "\r\n")+1 : at]
}

// continuation reads the quoted scalar that text starts with and refuses a following line that is not blank and starts before the column.
func continuation(text string, column int, inFlow bool) error {
	quote := text[0]
	for i := 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			if quote != '"' || i+1 >= len(text) {
				continue
			}
			if text[i+1] != '\n' && text[i+1] != '\r' {
				i++
				continue
			}
			// An escaped line break directly followed by the closing quote: the reader ends the scalar there, whatever the column is. In a flow collection
			// it still asks the column of what follows on that line.
			end := i + 2
			if strings.HasPrefix(text[i+1:], "\r\n") {
				end++
			}
			if end < len(text) && text[end] == quote {
				rest := strings.TrimLeft(text[end+1:], " ")
				if !inFlow || 1+len(text[end+1:])-len(rest) >= column {
					return nil
				}
			}
		case quote:
			if quote == '\'' && i+1 < len(text) && text[i+1] == '\'' {
				i++
				continue
			}
			return nil
		case '\n', '\r':
			j := i + 1
			for j < len(text) && text[j] == ' ' {
				j++
			}
			if j < len(text) && text[j] != '\n' && text[j] != '\r' && j-i-1 < column {
				return &Error{Kind: ErrSyntax, Detail: "invalid indentation in quoted scalar"}
			}
		}
	}
	return nil
}
