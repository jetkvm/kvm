package kvm

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Names of the certificates on the settings page. pkix.Name.String() knows only
// a few attribute types, shows the others as an OID and hex (domainComponent,
// which directory based CAs use, among them), and does not keep the grouping or
// always the order of the certificate. This writes the RFC 4514 form from the
// encoded name instead.
//
// A name comes from whoever made the certificate, so it is written to read left
// to right with nothing hidden in it, and its length is bounded.

const (
	// extraCAMaxName bounds one name, in bytes as encoding/json writes it (one
	// per character for plain ASCII). The settings answers carry at most
	// 2 * extraCAMaxListed names, which keeps them far below 256 KiB.
	extraCAMaxName = 1024
	// Both markers start with a <, which is always escaped in a value, so a
	// certificate cannot forge them.
	extraCANameShortened = "<shortened>"
	extraCANameUnshown   = "<name cannot be shown>"
)

// extraCAAttributeNames are the attribute types shown by short name.
var extraCAAttributeNames = map[string]string{
	"2.5.4.3":                    "CN",
	"2.5.4.5":                    "SERIALNUMBER",
	"2.5.4.6":                    "C",
	"2.5.4.7":                    "L",
	"2.5.4.8":                    "ST",
	"2.5.4.9":                    "STREET",
	"2.5.4.10":                   "O",
	"2.5.4.11":                   "OU",
	"2.5.4.17":                   "POSTALCODE",
	"0.9.2342.19200300.100.1.1":  "UID",
	"0.9.2342.19200300.100.1.25": "DC",
	"1.2.840.113549.1.9.1":       "emailAddress",
}

type extraCAAttribute struct {
	Type  asn1.ObjectIdentifier
	Value asn1.RawValue
}

// The SET suffix of the type name makes encoding/asn1 read it as a SET.
type extraCARDNSET []extraCAAttribute

// extraCAName formats a certificate name. raw is its DER encoding (RawSubject
// or RawIssuer) and parsed is Names of the same name as crypto/x509 parsed it:
// the decoded values, in the order of the encoding. If the two do not agree
// exactly, the name is not shown.
func extraCAName(raw []byte, parsed pkix.Name) string {
	var rdns []extraCARDNSET
	if rest, err := asn1.Unmarshal(raw, &rdns); err != nil || len(rest) != 0 {
		return extraCANameUnshown
	}
	// encoding/asn1 skips extra elements at the end of an attribute. Encoding
	// what was read gives a different length if it skipped any.
	if encoded, err := asn1.Marshal(rdns); err != nil || len(encoded) != len(raw) {
		return extraCANameUnshown
	}
	values := parsed.Names
	for _, rdn := range rdns {
		if len(rdn) == 0 || len(rdn) > len(values) {
			return extraCANameUnshown
		}
		for j, attribute := range rdn {
			if !attribute.Type.Equal(values[j].Type) {
				return extraCANameUnshown
			}
		}
		values = values[len(rdn):]
	}
	if len(values) != 0 {
		return extraCANameUnshown
	}

	var out extraCANameWriter
	end := len(parsed.Names)
	// RFC 4514 writes the last RDN of the encoding first.
	for i := len(rdns) - 1; i >= 0 && !out.full; i-- {
		if i < len(rdns)-1 {
			out.write(",")
		}
		end -= len(rdns[i])
		for j, attribute := range rdns[i] {
			if j > 0 {
				out.write("+")
			}
			out.attribute(attribute, parsed.Names[end+j].Value)
		}
	}
	return out.String()
}

// extraCANameWriter builds a name of at most extraCAMaxName. It is written in
// whole pieces, so a shortened name never ends inside a character or an escape.
type extraCANameWriter struct {
	text strings.Builder
	size int  // of text, as counted by extraCAJSONLen
	cut  int  // length of the longest prefix of text that leaves room for the marker
	full bool // something did not fit
}

func extraCAJSONLen(s string) int {
	encoded, _ := json.Marshal(s) // a string always encodes
	return len(encoded) - 2       // without the quotes
}

func (w *extraCANameWriter) write(piece string) {
	if w.full {
		return
	}
	size := w.size + extraCAJSONLen(piece)
	if size > extraCAMaxName {
		w.full = true
		return
	}
	w.size = size
	w.text.WriteString(piece)
	if size+extraCAJSONLen(extraCANameShortened) <= extraCAMaxName {
		w.cut = w.text.Len()
	}
}

func (w *extraCANameWriter) String() string {
	if w.full {
		return w.text.String()[:w.cut] + extraCANameShortened
	}
	return w.text.String()
}

// attribute writes one attribute. A type without a short name, and a value that
// is not a string, is shown as # and the hex of its encoding.
func (w *extraCANameWriter) attribute(attribute extraCAAttribute, value any) {
	oid := attribute.Type.String()
	name, known := extraCAAttributeNames[oid]
	if !known {
		name = oid
	}
	w.write(name + "=")
	text, isString := value.(string)
	if known && isString {
		w.value(text)
		return
	}
	w.write("#")
	for i := 0; i < len(attribute.Value.FullBytes) && !w.full; i++ {
		w.write(hex.EncodeToString(attribute.Value.FullBytes[i : i+1]))
	}
}

// value writes a string value, escaped as RFC 4514 section 2.4 does, so that it
// cannot read as another attribute. Characters that extraCAHidden reports are
// written as the hex of their UTF-8 bytes, which the RFC allows for any
// character.
func (w *extraCANameWriter) value(value string) {
	for i, c := range value {
		if w.full {
			return
		}
		switch {
		case extraCAHidden(c):
			var escaped strings.Builder
			for _, b := range []byte(string(c)) {
				fmt.Fprintf(&escaped, `\%02X`, b)
			}
			w.write(escaped.String())
		case strings.ContainsRune(`,+"\<>;`, c),
			c == ' ' && (i == 0 || i == len(value)-1),
			c == '#' && i == 0:
			w.write(`\` + string(c))
		default:
			w.write(string(c))
		}
	}
}

// extraCARightToLeft holds the Unicode blocks set aside for right-to-left
// scripts (Hebrew, Arabic, Syriac, Thaana, NKo, Adlam and the others),
// including the punctuation and digits in them that belong to no one script.
var extraCARightToLeft = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x0590, Hi: 0x08ff, Stride: 1},
		{Lo: 0xfb1d, Hi: 0xfdff, Stride: 1},
		{Lo: 0xfe70, Hi: 0xfeff, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x10800, Hi: 0x10fff, Stride: 1},
		{Lo: 0x1e800, Hi: 0x1efff, Stride: 1},
	},
}

// extraCABlank holds printable characters that show as nothing and are in none
// of the Unicode properties below: the blank braille pattern and the musical
// null notehead.
var extraCABlank = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x2800, Hi: 0x2800, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x1d159, Hi: 0x1d159, Stride: 1}},
}

// extraCAHidden reports whether c must not appear as itself: it is not
// printable (controls, formatting characters, spaces other than U+0020), is
// invisible, or would be laid out right to left.
func extraCAHidden(c rune) bool {
	return !unicode.IsPrint(c) || unicode.In(c,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector,
		extraCABlank, extraCARightToLeft)
}
