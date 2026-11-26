// Package telemetry holds the metrics of the gateway and the rules for what a
// log line can say about an error. It knows the Prometheus text exposition
// format, version 0.0.4 (D0038), and nothing about the gateway.
//
// Names and label names are constants of the caller. Label values must come
// from a small known set: each new combination makes a series that stays in
// memory. A label value must never hold a token, a query string or personal
// data.
package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Kind is the type of a metric.
type Kind string

const (
	// KindCounter marks a value that only grows.
	KindCounter Kind = "counter"
	// KindGauge marks a value that can go up and down.
	KindGauge Kind = "gauge"

	kindHistogram Kind = "histogram"
)

// Family is one metric with all its samples at one moment.
type Family struct {
	Name string
	Help string
	Kind Kind
	// Labels are the label names. Each sample has one value for each name.
	Labels  []string
	Samples []Sample
}

// Sample is the value of one series.
type Sample struct {
	Values []string
	Value  float64

	suffix string // of a histogram series
	bound  string // the "le" label of a histogram bucket
}

// Collector returns families at the time of a scrape. Use one for values that
// another part of the program keeps.
type Collector func(ctx context.Context) []Family

// Registry holds the metrics of a process. It serves them over HTTP. It is safe
// for concurrent use.
type Registry struct {
	mu         sync.Mutex
	collectors []Collector
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

// Register adds a collector. The output keeps the order of registration.
func (r *Registry) Register(c Collector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.collectors = append(r.collectors, c)
}

// Write writes all metrics in the text exposition format.
func (r *Registry) Write(ctx context.Context, w io.Writer) error {
	r.mu.Lock()
	collectors := slices.Clone(r.collectors)
	r.mu.Unlock()

	var buf bytes.Buffer
	for _, collect := range collectors {
		for _, f := range collect(ctx) {
			f.write(&buf)
		}
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// ServeHTTP answers one scrape.
func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	// A write error means that the scraper is gone. There is no one to tell.
	_ = r.Write(req.Context(), w)
}

var (
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	valueEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
)

func (f Family) write(buf *bytes.Buffer) {
	fmt.Fprintf(buf, "# HELP %s %s\n# TYPE %s %s\n", f.Name, helpEscaper.Replace(f.Help), f.Name, f.Kind)
	for _, s := range f.Samples {
		buf.WriteString(f.Name)
		buf.WriteString(s.suffix)
		separator := byte('{')
		label := func(name, value string) {
			buf.WriteByte(separator)
			separator = ','
			fmt.Fprintf(buf, `%s="%s"`, name, valueEscaper.Replace(value))
		}
		for i, name := range f.Labels {
			label(name, s.Values[i])
		}
		if s.bound != "" {
			label("le", s.bound)
		}
		if separator == ',' {
			buf.WriteByte('}')
		}
		buf.WriteByte(' ')
		buf.WriteString(formatValue(s.Value))
		buf.WriteByte('\n')
	}
}

func formatValue(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// vector holds one value of type T for each combination of label values.
type vector[T any] struct {
	labels []string

	mu     sync.Mutex
	series map[string]*series[T]
}

type series[T any] struct {
	values []string
	data   T
}

func newVector[T any](labels []string) vector[T] {
	return vector[T]{labels: labels, series: make(map[string]*series[T])}
}

// update changes the value of one series under the lock. It creates the series
// on first use.
func (v *vector[T]) update(values []string, change func(*T)) {
	if len(values) != len(v.labels) {
		panic(fmt.Sprintf("telemetry: got %d label values for the labels %q", len(values), v.labels))
	}
	// The byte 0xff is not part of any UTF-8 string, so keys cannot collide.
	key := strings.Join(values, "\xff")
	v.mu.Lock()
	defer v.mu.Unlock()
	s, ok := v.series[key]
	if !ok {
		s = &series[T]{values: slices.Clone(values)}
		v.series[key] = s
	}
	change(&s.data)
}

// each calls visit for the series in the order of their label values, under the
// lock.
func (v *vector[T]) each(visit func(values []string, data *T)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, key := range slices.Sorted(maps.Keys(v.series)) {
		visit(v.series[key].values, &v.series[key].data)
	}
}

// Counter is a counter with labels.
type Counter struct{ vector[float64] }

// NewCounter registers a counter with the given label names.
func (r *Registry) NewCounter(name, help string, labels ...string) *Counter {
	c := &Counter{newVector[float64](labels)}
	r.Register(func(context.Context) []Family {
		f := Family{Name: name, Help: help, Kind: KindCounter, Labels: labels}
		c.each(func(values []string, total *float64) {
			f.Samples = append(f.Samples, Sample{Values: values, Value: *total})
		})
		return []Family{f}
	})
	return c
}

// Add adds a value that is not negative to one series.
func (c *Counter) Add(delta float64, values ...string) {
	c.update(values, func(total *float64) { *total += delta })
}

// Histogram counts observations in fixed buckets, with labels.
type Histogram struct {
	vector[distribution]
	bounds []float64
}

type distribution struct {
	// buckets has one counter for each bound and one for the values above the
	// last bound. The counters are not cumulative.
	buckets []uint64
	count   uint64
	sum     float64
}

// NewHistogram registers a histogram. The bounds are the upper limits of the
// buckets in increasing order, without infinity.
func (r *Registry) NewHistogram(name, help string, bounds []float64, labels ...string) *Histogram {
	h := &Histogram{vector: newVector[distribution](labels), bounds: slices.Clone(bounds)}
	r.Register(func(context.Context) []Family {
		f := Family{Name: name, Help: help, Kind: kindHistogram, Labels: labels}
		h.each(func(values []string, d *distribution) {
			var cumulative uint64
			for i, n := range d.buckets {
				cumulative += n
				bound := "+Inf"
				if i < len(h.bounds) {
					bound = formatValue(h.bounds[i])
				}
				f.Samples = append(f.Samples, Sample{Values: values, Value: float64(cumulative), suffix: "_bucket", bound: bound})
			}
			f.Samples = append(f.Samples,
				Sample{Values: values, Value: d.sum, suffix: "_sum"},
				Sample{Values: values, Value: float64(d.count), suffix: "_count"})
		})
		return []Family{f}
	})
	return h
}

// Observe adds one value to one series.
func (h *Histogram) Observe(value float64, values ...string) {
	// A value equal to a bound belongs to the bucket of that bound.
	i, _ := slices.BinarySearch(h.bounds, value)
	h.update(values, func(d *distribution) {
		if d.buckets == nil {
			d.buckets = make([]uint64, len(h.bounds)+1)
		}
		d.buckets[i]++
		d.count++
		d.sum += value
	})
}
