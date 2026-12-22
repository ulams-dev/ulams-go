package core_test

// The Prometheus text renderer and the metrics registry tests, ported from
// api/packages/core/tests/Features/PrometheusTextTest.php. The PHP test
// parses the rendered text back with a ParsesPrometheusText concern; the Go
// port asserts the rendered lines directly, which covers the same escaping,
// help/type headers, label order and special float formatting.

import (
	"context"
	"math"
	"strings"
	"testing"

	"app/core"
)

// TestRenderPrometheusTextRendersHelpTypeAndEscapedLabels ports
// PrometheusTextTest::testRendersHelpTypeAndEscapedLabels: the help and type
// headers, the escaped label values (double quote, backslash, newline), the
// label order the collector wrote, the sample without labels, and the empty
// family being skipped.
func TestRenderPrometheusTextRendersHelpTypeAndEscapedLabels(t *testing.T) {
	text := core.RenderPrometheusText([]core.Metric{
		core.Gauge("ulams_demo", "Line one\nline two", []core.Sample{
			{Value: 3, Labels: []core.Label{{Name: "queue", Value: "default"}}},
			{Value: 0.25, Labels: []core.Label{{Name: "host", Value: `a"b\c`}, {Name: "note", Value: "x\ny"}}},
			{Value: 1},
		}),
		core.Gauge("ulams_empty", "Skipped.", nil),
	})

	for _, want := range []string{
		"# HELP ulams_demo Line one\\nline two\n",
		"# TYPE ulams_demo gauge\n",
		"ulams_demo{queue=\"default\"} 3\n",
		// The host value a"b\c renders as a\"b\\c and the note's newline as \n.
		"ulams_demo{host=\"a\\\"b\\\\c\",note=\"x\\ny\"} 0.25\n",
		"ulams_demo 1\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered text misses %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "ulams_empty") {
		t.Errorf("the empty family must be skipped:\n%s", text)
	}
}

// TestRenderPrometheusTextSpecialFloats ports
// PrometheusTextTest::testSpecialFloats: the infinities and NaN keep their
// exposition spellings, and a float too small to show rounds to 0.
func TestRenderPrometheusTextSpecialFloats(t *testing.T) {
	text := core.RenderPrometheusText([]core.Metric{
		core.Gauge("ulams_f", "F.", []core.Sample{
			{Value: math.Inf(1)},
			{Value: math.Inf(-1)},
			{Value: math.NaN()},
			{Value: 1.5e-7},
		}),
	})

	for _, want := range []string{"ulams_f +Inf\n", "ulams_f -Inf\n", "ulams_f NaN\n", "ulams_f 0\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered text misses %q:\n%s", want, text)
		}
	}
}

// TestMetricsRegistryCollectsAndReportsFailedCollectors covers the Go port's
// registry behaviour the PHP test does not reach: a collector that panics is
// reported down in ulams_collector_up and skipped, so the healthy collector
// still answers.
func TestMetricsRegistryCollectsAndReportsFailedCollectors(t *testing.T) {
	registry := core.NewMetricsRegistry()
	registry.Register("good", func(ctx context.Context) ([]core.Metric, error) {
		return []core.Metric{core.Gauge("ulams_good", "Good.", []core.Sample{{Value: 1}})}, nil
	})
	registry.Register("bad", func(ctx context.Context) ([]core.Metric, error) {
		panic("boom")
	})

	text := registry.Render(context.Background())

	for _, want := range []string{
		"ulams_good 1\n",
		"ulams_collector_up{collector=\"good\"} 1\n",
		"ulams_collector_up{collector=\"bad\"} 0\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered text misses %q:\n%s", want, text)
		}
	}
}