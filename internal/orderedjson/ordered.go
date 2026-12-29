// Package orderedjson preserves YAML mapping order for existing JSON digests.
package orderedjson

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"go.yaml.in/yaml/v3"
)

// The reviewed JSON digest includes source mapping order.
func Write(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		open, close := '[', ']'
		if n.Kind == yaml.MappingNode {
			open, close = '{', '}'
		}
		buf.WriteRune(open)
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 1 {
				buf.WriteByte(':')
			} else if i > 0 {
				buf.WriteByte(',')
			}
			if err := Write(buf, c); err != nil {
				return err
			}
		}
		buf.WriteRune(close)
	case yaml.ScalarNode:
		var value any
		if err := n.Decode(&value); err != nil {
			return err
		}
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		buf.Write(b)
	default:
		return errors.New("unsupported YAML node")
	}
	return nil
}
