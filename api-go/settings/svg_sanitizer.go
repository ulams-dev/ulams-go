package settings

import (
	"bytes"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// The SVG logo allow-list: the Go port of
// Ulams\Settings\Support\SvgSanitizer (api/packages/settings/src/Support/SvgSanitizer.php).
//
// Sanitize checks and rewrites an uploaded SVG logo. It is an allow-list, not
// a block-list: only the drawing elements and presentation attributes below
// survive, and anything else makes the upload fail with the name of the
// offending element or attribute (a logo is drawn with shapes, it never needs
// a script, a style sheet, an embedded page or a reference to another
// address). The returned string is the re-serialised document, never the
// bytes that were uploaded, so a polyglot or an XML trick cannot ride along.
//
// Refused: a DOCTYPE or entities, processing instructions, `script`, `style`,
// `foreignObject`, `a`, `image`, `iframe`, `animate*` and `set` (they can
// rewrite an attribute after the check), event attributes, `href` values
// other than a `#fragment`, and `url()` values other than `url(#fragment)`.
//
// The PHP sanitiser parses with DOM/libxml; the Go port walks the document
// with the standard library's encoding/xml and re-serialises it by hand.
// There is no SVG library in the Go toolchain and the allow-list is small
// enough to port by hand, so the dependency tree stays flat.

const (
	// svgNamespace is the SVG namespace; the root element and every allowed
	// element must carry it.
	svgNamespace = "http://www.w3.org/2000/svg"
	// xlinkNamespace is the xlink namespace, allowed for `href` only.
	xlinkNamespace = "http://www.w3.org/1999/xlink"
	// xmlNamespace is the XML namespace; `xml:space` is the only attribute
	// it may carry.
	xmlNamespace = "http://www.w3.org/XML/1998/namespace"
)

const (
	// svgMaxElements is the element count a logo may carry.
	svgMaxElements = 2000
	// svgMaxDepth is how deeply elements may nest.
	svgMaxDepth = 32
)

// svgElements is the allow-list of element local names (lower case).
var svgElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "title": true, "desc": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true,
	"polyline": true, "polygon": true, "text": true, "tspan": true,
	"lineargradient": true, "radialgradient": true, "stop": true,
	"clippath": true, "mask": true, "use": true, "symbol": true,
}

// svgAttributes is the allow-list of attribute local names (lower case).
var svgAttributes = map[string]bool{
	"id": true, "class": true, "viewbox": true, "width": true, "height": true,
	"x": true, "y": true, "cx": true, "cy": true, "r": true, "rx": true,
	"ry": true, "x1": true, "y1": true, "x2": true, "y2": true, "d": true,
	"points": true, "fill": true, "fill-opacity": true, "fill-rule": true,
	"clip-rule": true, "stroke": true, "stroke-width": true,
	"stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true,
	"stroke-dasharray": true, "stroke-dashoffset": true, "stroke-opacity": true,
	"opacity": true, "transform": true, "offset": true, "stop-color": true,
	"stop-opacity": true, "gradientunits": true, "gradienttransform": true,
	"spreadmethod": true, "fx": true, "fy": true, "clip-path": true,
	"mask": true, "clippathunits": true, "maskunits": true,
	"maskcontentunits": true, "preserveaspectratio": true, "version": true,
	"font-family": true, "font-size": true, "font-weight": true,
	"font-style": true, "text-anchor": true, "dominant-baseline": true,
	"letter-spacing": true, "dx": true, "dy": true, "role": true,
	"aria-label": true, "aria-hidden": true, "aria-labelledby": true,
	"focusable": true, "display": true, "visibility": true, "style": true,
	"vector-effect": true,
}

// svgTextElements are the elements whose text content survives; text
// anywhere else is refused.
var svgTextElements = map[string]bool{
	"text": true, "tspan": true, "title": true, "desc": true,
}

var (
	// svgDoctypePattern finds a DOCTYPE or entity declaration: the place
	// entity attacks start, and no logo needs one.
	svgDoctypePattern = regexp.MustCompile(`(?i)<!\s*(DOCTYPE|ENTITY|ELEMENT|ATTLIST)`)
	// svgPIPattern finds a processing instruction start.
	svgPIPattern = regexp.MustCompile(`<\?`)
	// svgXMLPIPattern is what may follow `<?`: the XML declaration only.
	svgXMLPIPattern = regexp.MustCompile(`(?i)^xml\s`)
	// svgFragmentPattern is the only `href` value a logo may carry.
	svgFragmentPattern = regexp.MustCompile(`^#[A-Za-z_][\w.:-]*$`)
	// svgUnsafeValuePattern finds a value that can run or reach out.
	svgUnsafeValuePattern = regexp.MustCompile(`javascript\s*:|vbscript\s*:|data\s*:|expression\s*\(|@import|<|\\`)
	// svgURLPattern finds every url() in a value.
	svgURLPattern = regexp.MustCompile(`url\s*\(([^)]*)\)`)
	// svgURLTargetPattern is the only url() target a logo may carry.
	svgURLTargetPattern = regexp.MustCompile(`^\s*['"]?#[a-z_][\w.:-]*['"]?\s*$`)
	// svgViewBoxPattern reads the four numbers of a viewBox attribute.
	svgViewBoxPattern = regexp.MustCompile(`^\s*(-?[\d.]+)[\s,]+(-?[\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)\s*$`)
	// svgNumberPrefixPattern reads the leading number of an attribute
	// value, the way PHP's (float) cast does.
	svgNumberPrefixPattern = regexp.MustCompile(`^\s*[-+]?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?`)
)

// UnsafeSvgError is the error Sanitize answers when an SVG cannot be made
// safe to serve; the message says what was found, for the admin who uploaded
// it. It is the Go counterpart of Ulams\Settings\Support\UnsafeSvg, a
// RuntimeException carrying the reason.
type UnsafeSvgError struct {
	// Reason is what was found in the SVG.
	Reason string
}

// Error answers the reason, the way the PHP exception carries its message.
func (e *UnsafeSvgError) Error() string { return e.Reason }

// ErrSVGSizeUnknown is the error Size answers when the SVG's intrinsic size
// cannot be read; PHP's SvgSanitizer::size answers null in the same cases.
var ErrSVGSizeUnknown = errors.New("the SVG's intrinsic size could not be read")

// Sanitize checks and rewrites an uploaded SVG logo and answers the
// re-serialised document. It answers an *UnsafeSvgError when the SVG carries
// anything outside the allow-list or exceeds the complexity limits.
func Sanitize(svg string) (string, error) {
	// A BOM and leading blank space are not part of the document.
	svg = strings.TrimLeft(svg, "\uFEFF \t\r\n")
	// A DOCTYPE is where entity attacks start, and no logo needs one.
	if svgDoctypePattern.MatchString(svg) {
		return "", &UnsafeSvgError{Reason: "The SVG contains a DOCTYPE or entity declaration, which is not allowed."}
	}
	// Every processing instruction must be the XML declaration.
	for _, match := range svgPIPattern.FindAllStringIndex(svg, -1) {
		if !svgXMLPIPattern.MatchString(svg[match[1]:]) {
			return "", &UnsafeSvgError{Reason: "The SVG contains a processing instruction, which is not allowed."}
		}
	}

	return newSVGSanitiser().run(svg)
}

// Size reads the SVG's intrinsic dimensions from its `viewBox` or its
// `width`/`height`, as far as they can be read. It answers ErrSVGSizeUnknown
// when the document does not parse or carries no readable dimensions; PHP's
// SvgSanitizer::size answers null in the same cases.
func Size(svg string) ([2]int, error) {
	decoder := xml.NewDecoder(strings.NewReader(svg))
	for {
		token, err := decoder.Token()
		if err != nil {
			return [2]int{}, ErrSVGSizeUnknown
		}
		element, ok := token.(xml.StartElement)
		if !ok {
			continue
		}

		var viewBox, width, height string
		for _, attribute := range element.Attr {
			if attribute.Name.Space != "" {
				continue
			}
			switch attribute.Name.Local {
			case "viewBox":
				viewBox = attribute.Value
			case "width":
				width = attribute.Value
			case "height":
				height = attribute.Value
			}
		}

		if match := svgViewBoxPattern.FindStringSubmatch(viewBox); match != nil {
			w, wErr := strconv.ParseFloat(match[3], 64)
			h, hErr := strconv.ParseFloat(match[4], 64)
			if wErr == nil && hErr == nil && w > 0 && h > 0 {
				return [2]int{int(w), int(h)}, nil
			}
		}
		w := phpFloatCast(width)
		h := phpFloatCast(height)
		if w > 0 && h > 0 {
			return [2]int{int(w), int(h)}, nil
		}

		return [2]int{}, ErrSVGSizeUnknown
	}
}

// svgSanitiser walks the document once, checking every element and attribute
// against the allow-list and re-serialising what survives.
type svgSanitiser struct {
	out      bytes.Buffer
	depth    int
	count    int
	prefixes map[string]string
	stack    []svgOpenElement
	rootSeen bool
	rootDone bool
}

// svgOpenElement is an element whose start tag is written but whose end is
// not yet known: tagEnd is the index of the ">" that closes its start tag, so
// an element that turns out to be empty can be re-written as a self-closing
// tag.
type svgOpenElement struct {
	display    string
	localLower string
	tagEnd     int
	content    bool
}

func newSVGSanitiser() *svgSanitiser {
	return &svgSanitiser{prefixes: map[string]string{}}
}

func (s *svgSanitiser) run(svg string) (string, error) {
	decoder := xml.NewDecoder(strings.NewReader(svg))
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}

			return "", &UnsafeSvgError{Reason: "The file is not well-formed SVG (XML)."}
		}

		switch typed := token.(type) {
		case xml.StartElement:
			if err := s.start(typed); err != nil {
				return "", err
			}
		case xml.EndElement:
			if err := s.end(typed); err != nil {
				return "", err
			}
		case xml.CharData:
			if err := s.text(string(typed)); err != nil {
				return "", err
			}
		case xml.Comment:
			// Comments are dropped: the re-serialised document never
			// carries them.
		case xml.ProcInst:
			if s.depth > 0 {
				return "", &UnsafeSvgError{Reason: "The SVG contains a node that is not allowed (type 7)."}
			}
			// Before the root only the XML declaration may stand here; the
			// pre-check above already refused every other processing
			// instruction.
		case xml.Directive:
			return "", &UnsafeSvgError{Reason: "The SVG contains a node that is not allowed (type 10)."}
		}
	}
	if !s.rootSeen {
		return "", &UnsafeSvgError{Reason: "The file is not well-formed SVG (XML)."}
	}

	return s.out.String(), nil
}

func (s *svgSanitiser) start(element xml.StartElement) error {
	if s.rootDone {
		return &UnsafeSvgError{Reason: "The file is not well-formed SVG (XML)."}
	}
	s.depth++
	s.count++
	if s.depth > svgMaxDepth || s.count > svgMaxElements {
		return &UnsafeSvgError{Reason: "The SVG is too complex for a logo."}
	}

	// Record the prefix declarations so an offending element or attribute
	// can be named the way PHP's DOM names it ("x:y"). The decoder reports
	// `xmlns:x` as the qualified name Space "xmlns", Local "x".
	for _, attribute := range element.Attr {
		if attribute.Name.Space == "xmlns" {
			s.prefixes[attribute.Name.Local] = attribute.Value
		}
	}

	if !s.rootSeen {
		s.rootSeen = true
		if element.Name.Space != svgNamespace || element.Name.Local != "svg" {
			return &UnsafeSvgError{Reason: "The root element must be an <svg> in the SVG namespace."}
		}
	}
	if element.Name.Space != svgNamespace || !svgElements[strings.ToLower(element.Name.Local)] {
		return &UnsafeSvgError{Reason: "The element <" + s.displayName(element.Name) + "> is not allowed in a logo."}
	}

	for _, attribute := range element.Attr {
		if err := s.checkAttribute(element, attribute); err != nil {
			return err
		}
	}

	// Write the start tag; the end tag is written when the element ends, or
	// the tag is re-written as self-closing when nothing is inside.
	s.out.WriteString("<")
	s.out.WriteString(element.Name.Local)
	for _, attribute := range element.Attr {
		s.out.WriteString(" ")
		s.out.WriteString(s.attrDisplayName(attribute.Name))
		s.out.WriteString(`="`)
		s.out.WriteString(escapeSVGAttributeValue(attribute.Value))
		s.out.WriteString(`"`)
	}
	s.out.WriteString(">")
	if len(s.stack) > 0 {
		parent := &s.stack[len(s.stack)-1]
		parent.content = true
	}
	s.stack = append(s.stack, svgOpenElement{
		display:    s.displayName(element.Name),
		localLower: strings.ToLower(element.Name.Local),
		tagEnd:     s.out.Len() - 1,
	})

	return nil
}

func (s *svgSanitiser) end(element xml.EndElement) error {
	s.depth--
	if len(s.stack) == 0 {
		return &UnsafeSvgError{Reason: "The file is not well-formed SVG (XML)."}
	}
	open := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	if !open.content {
		s.out.Truncate(open.tagEnd)
		s.out.WriteString("/>")
	} else {
		s.out.WriteString("</")
		s.out.WriteString(element.Name.Local)
		s.out.WriteString(">")
	}
	if len(s.stack) == 0 {
		s.rootDone = true
	}

	return nil
}

func (s *svgSanitiser) text(data string) error {
	// Text outside the root is dropped: the re-serialised document is the
	// root element alone.
	if s.depth == 0 {
		return nil
	}
	// Whitespace-only text is dropped, the way LIBXML_NOBLANKS does.
	if strings.TrimSpace(data) == "" {
		return nil
	}
	current := &s.stack[len(s.stack)-1]
	// Text belongs to the elements that show or name something; elsewhere
	// it is refused.
	if !svgTextElements[current.localLower] {
		return &UnsafeSvgError{Reason: "The SVG has text in <" + current.display + ">, which is not allowed."}
	}
	current.content = true
	writeSVGText(&s.out, data)

	return nil
}

func (s *svgSanitiser) checkAttribute(element xml.StartElement, attribute xml.Attr) error {
	name := strings.ToLower(attribute.Name.Local)

	// Namespace declarations: the SVG namespace and the (href-only) xlink
	// one. The decoder reports the default declaration as Space "", Local
	// "xmlns", and `xmlns:x` as Space "xmlns", Local "x".
	if (attribute.Name.Space == "" && name == "xmlns") || attribute.Name.Space == "xmlns" {
		if attribute.Value != svgNamespace && attribute.Value != xlinkNamespace {
			return &UnsafeSvgError{Reason: "The namespace " + truncateRunes(attribute.Value, 80) + " is not allowed in a logo."}
		}

		return nil
	}
	if attribute.Name.Space == xmlNamespace && name == "space" {
		return nil
	}
	display := s.attrDisplayName(attribute.Name)
	if attribute.Name.Space == "" && strings.HasPrefix(name, "on") {
		return &UnsafeSvgError{Reason: "The event attribute " + display + " is not allowed."}
	}
	if (attribute.Name.Space == "" || attribute.Name.Space == xlinkNamespace) && name == "href" {
		// Only `use` refers to something, and only inside the file.
		if strings.ToLower(element.Name.Local) != "use" || !svgFragmentPattern.MatchString(attribute.Value) {
			return &UnsafeSvgError{Reason: `The reference ` + display + `="…" is not allowed: only a #fragment inside the file on <use>.`}
		}

		return nil
	}
	if attribute.Name.Space != "" || !svgAttributes[name] {
		return &UnsafeSvgError{Reason: "The attribute " + display + " on <" + s.displayName(element.Name) + "> is not allowed in a logo."}
	}

	return checkSVGValue(display, attribute.Value)
}

// checkSVGValue refuses a value that can run or reach out, and every url()
// that points outside the file.
func checkSVGValue(name, value string) error {
	lower := strings.ToLower(html.UnescapeString(value))
	if svgUnsafeValuePattern.MatchString(lower) {
		return &UnsafeSvgError{Reason: "The value of " + name + " is not allowed."}
	}
	for _, match := range svgURLPattern.FindAllStringSubmatch(lower, -1) {
		if !svgURLTargetPattern.MatchString(match[1]) {
			return &UnsafeSvgError{Reason: "The value of " + name + " refers to another address with url(), which is not allowed."}
		}
	}

	return nil
}

// displayName names an element the way PHP's DOM nodeName does: "x:y" when a
// declared prefix carries the element's namespace, the local name otherwise.
func (s *svgSanitiser) displayName(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	for prefix, uri := range s.prefixes {
		if prefix != "" && uri == name.Space {
			return prefix + ":" + name.Local
		}
	}

	return name.Local
}

// attrDisplayName names an attribute the way PHP's DOM nodeName does.
func (s *svgSanitiser) attrDisplayName(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	if name.Space == "xmlns" {
		return "xmlns:" + name.Local
	}
	if name.Space == xmlNamespace {
		return "xml:" + name.Local
	}
	for prefix, uri := range s.prefixes {
		if prefix != "" && uri == name.Space {
			return prefix + ":" + name.Local
		}
	}

	return name.Local
}

// escapeSVGAttributeValue escapes a value for writing inside double quotes.
func escapeSVGAttributeValue(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '"':
			out.WriteString("&quot;")
		default:
			out.WriteByte(value[i])
		}
	}

	return out.String()
}

// writeSVGText escapes text for writing as character data.
func writeSVGText(out *bytes.Buffer, text string) {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		default:
			out.WriteByte(text[i])
		}
	}
}

// truncateRunes cuts s to n characters, the way mb_substr does.
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}

	return string(runes[:n])
}

// phpFloatCast is PHP's (float) cast: it reads the leading number of s and
// answers 0 when s starts with no number.
func phpFloatCast(s string) float64 {
	match := svgNumberPrefixPattern.FindString(s)
	if match == "" {
		return 0
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(match), 64)
	if err != nil {
		return 0
	}

	return value
}