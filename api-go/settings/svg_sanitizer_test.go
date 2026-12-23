package settings_test

import (
	"errors"
	"strings"
	"testing"

	"app/settings"
)

// The SVG logo allow-list: shapes pass (and are re-serialised), everything
// that can run or fetch is refused. The Go port of
// Ulams\Settings\Tests\Unit\SvgSanitizerTest.

const okSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40" role="img" aria-label="Acme"><defs><linearGradient id="g"><stop offset="0" stop-color="#c8102e"/><stop offset="1" stop-color="#600"/></linearGradient></defs><rect width="120" height="40" rx="6" fill="url(#g)"/><text x="10" y="26" font-family="serif" font-size="18" fill="#fff">Acme</text><use href="#g"/></svg>`

func TestShapesGradientsAndTextPass(t *testing.T) {
	out, err := settings.Sanitize(okSVG)
	if err != nil {
		t.Fatalf("The sanitised SVG should pass, got: %v", err)
	}
	if !strings.Contains(out, "<rect") {
		t.Errorf("The output should carry the rect, got: %s", out)
	}
	if !strings.Contains(out, "url(#g)") {
		t.Errorf("The output should carry the gradient reference, got: %s", out)
	}
	size, err := settings.Size(out)
	if err != nil {
		t.Fatalf("The size should read, got: %v", err)
	}
	if size != [2]int{120, 40} {
		t.Errorf("The size should be [120 40], got %v", size)
	}
}

func TestAnXMLDeclarationAndCommentsAreFine(t *testing.T) {
	out, err := settings.Sanitize("\uFEFF<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- made in an editor --><svg xmlns=\"http://www.w3.org/2000/svg\" width=\"10\" height=\"10\"><circle r=\"4\"/></svg>")
	if err != nil {
		t.Fatalf("The declaration and the comment should pass, got: %v", err)
	}
	if strings.Contains(out, "made in an editor") {
		t.Errorf("The output should drop the comment, got: %s", out)
	}
	if strings.Contains(out, "<?xml") {
		t.Errorf("The output should drop the declaration, got: %s", out)
	}
	size, err := settings.Size(out)
	if err != nil {
		t.Fatalf("The size should read, got: %v", err)
	}
	if size != [2]int{10, 10} {
		t.Errorf("The size should be [10 10], got %v", size)
	}
}

// unsafeSVGs are the SVGs the sanitiser refuses, each with the word the
// reason must carry. The Go port of SvgSanitizerTest::unsafe.
func unsafeSVGs() []struct {
	name     string
	svg      string
	mentions string
} {
	const ns = `xmlns="http://www.w3.org/2000/svg"`

	return []struct {
		name     string
		svg      string
		mentions string
	}{
		{"script element", "<svg " + ns + "><script>alert(1)</script></svg>", "script"},
		{"script in a group", "<svg " + ns + "><g><script>alert(1)</script></g></svg>", "script"},
		{"style element", "<svg " + ns + "><style>*{background:url(http://evil/x)}</style></svg>", "style"},
		{"foreignObject", "<svg " + ns + `><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject></svg>`, "foreignObject"},
		{"anchor", "<svg " + ns + `><a href="javascript:alert(1)"><rect width="1" height="1"/></a></svg>`, "<a>"},
		{"embedded image", "<svg " + ns + `><image href="http://evil/x.png"/></svg>`, "image"},
		{"iframe", "<svg " + ns + `><iframe src="http://evil"/></svg>`, "iframe"},
		{"animate rewrites href", "<svg " + ns + `><use href="#a"><animate attributeName="href" to="http://evil"/></use></svg>`, "animate"},
		{"set rewrites href", "<svg " + ns + `><set attributeName="onload" to="alert(1)"/></svg>`, "set"},
		{"onload", "<svg " + ns + ` onload="alert(1)"><rect/></svg>`, "onload"},
		{"onclick on a shape", "<svg " + ns + `><rect onclick="alert(1)" width="1" height="1"/></svg>`, "onclick"},
		{"ONLOAD upper case", "<svg " + ns + ` ONLOAD="alert(1)"><rect/></svg>`, "ONLOAD"},
		{"external use", "<svg " + ns + `><use href="http://evil/x.svg#a"/></svg>`, "href"},
		{"xlink external use", "<svg " + ns + ` xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="https://evil/x.svg#a"/></svg>`, "href"},
		{"javascript use", "<svg " + ns + `><use href="javascript:alert(1)"/></svg>`, "href"},
		{"href on a shape", "<svg " + ns + `><rect href="#a"/></svg>`, "href"},
		{"url to another address", "<svg " + ns + `><rect fill="url(http://evil/x)"/></svg>`, "url()"},
		{"url in a style attribute", "<svg " + ns + `><rect style="fill:url('https://evil/x')"/></svg>`, "url()"},
		{"data uri", "<svg " + ns + `><rect fill="url(data:image/svg+xml;base64,AAAA)"/></svg>`, "fill"},
		{"expression", "<svg " + ns + `><rect style="width:expression(alert(1))"/></svg>`, "style"},
		{"css import", "<svg " + ns + `><rect style="@import 'x'"/></svg>`, "style"},
		{"javascript value", "<svg " + ns + `><rect fill="javascript:alert(1)"/></svg>`, "fill"},
		{"entity encoded javascript", "<svg " + ns + `><rect fill="&#106;avascript:alert(1)"/></svg>`, "fill"},
		{"unknown attribute", "<svg " + ns + `><rect data-x="1"/></svg>`, "data-x"},
		{"other namespace element", "<svg " + ns + `><x:y xmlns:x="http://evil/ns"/></svg>`, "x:y"},
		{"foreign namespace declaration", "<svg " + ns + ` xmlns:x="http://evil/ns"><rect/></svg>`, "namespace"},
		{"html root", `<html xmlns="http://www.w3.org/1999/xhtml"><body>x</body></html>`, "svg"},
		{"svg without namespace", "<svg><rect/></svg>", "svg"},
		{"doctype", "<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\"><svg " + ns + "/>", "DOCTYPE"},
		{"entity bomb", "<!DOCTYPE svg [<!ENTITY a \"aaaaaaaaaa\"><!ENTITY b \"&a;&a;&a;&a;\">]><svg " + ns + "><text>&b;</text></svg>", "DOCTYPE"},
		{"xxe", "<!DOCTYPE svg [<!ENTITY x SYSTEM \"file:///etc/passwd\">]><svg " + ns + "><text>&x;</text></svg>", "DOCTYPE"},
		{"processing instruction", "<?xml-stylesheet href=\"http://evil/x.css\"?><svg " + ns + "/>", "processing"},
		{"text in a shape", "<svg " + ns + "><rect>hello</rect></svg>", "text"},
		{"not xml", "this is not svg", "well-formed"},
		{"truncated", "<svg " + ns + "><rect", "well-formed"},
		{"cdata script", "<svg " + ns + "><script><![CDATA[alert(1)]]></script></svg>", "script"},
	}
}

func TestRefusesAndSaysWhat(t *testing.T) {
	for _, testCase := range unsafeSVGs() {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := settings.Sanitize(testCase.svg)
			var unsafe *settings.UnsafeSvgError
			if !errors.As(err, &unsafe) {
				t.Fatalf("The SVG should have been refused, got no UnsafeSvgError (err: %v)", err)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(testCase.mentions)) {
				t.Errorf("The reason %q should mention %q", err.Error(), testCase.mentions)
			}
		})
	}
}

func TestTooManyElementsAndTooDeepAreRefused(t *testing.T) {
	const ns = ` xmlns="http://www.w3.org/2000/svg"`
	wide := "<svg" + ns + ">" + strings.Repeat("<rect/>", 2001) + "</svg>"
	deep := "<svg" + ns + ">" + strings.Repeat("<g>", 40) + strings.Repeat("</g>", 40) + "</svg>"
	for _, svg := range []string{wide, deep} {
		_, err := settings.Sanitize(svg)
		var unsafe *settings.UnsafeSvgError
		if !errors.As(err, &unsafe) {
			t.Fatalf("Too complex, got no UnsafeSvgError (err: %v)", err)
		}
		if !strings.Contains(strings.ToLower(err.Error()), "complex") {
			t.Errorf("The reason %q should say the SVG is too complex", err.Error())
		}
	}
}