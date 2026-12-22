// Package metrics publica as métricas de um processo no formato do Prometheus.
// É o único que conhece a biblioteca: os outros recebem funções e interfaces.
//
// A quantidade de séries é limitada por construção: cada rótulo declara os
// valores que aceita, e o que vier de fora da lista é contado como "other". Por
// isso nenhum rótulo consegue levar id, e-mail, endereço ou domínio.
package metrics

import (
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// prefix começa o nome de toda métrica da plataforma.
const prefix = "remote_agents_"

// Other é o valor de um rótulo fora da lista.
const Other = "other"

// Label é um rótulo e os valores que ele aceita.
type Label struct {
	Name   string
	Values []string
}

func (l Label) accept(value string) string {
	if slices.Contains(l.Values, value) {
		return value
	}
	return Other
}

func names(labels []Label) []string {
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = l.Name
	}
	return out
}

// accept troca os valores fora da lista. Faltar ou sobrar valor é erro de quem
// programou, e a biblioteca o acusa.
func accept(labels []Label, values []string) []string {
	out := slices.Clone(values)
	for i := range min(len(labels), len(out)) {
		out[i] = labels[i].accept(out[i])
	}
	return out
}

// Registry reúne as métricas de um processo.
type Registry struct {
	reg   *prometheus.Registry
	add   prometheus.Registerer
	start time.Time
}

// New cria o registro, já com a versão e as métricas do Go e do processo. Toda
// série leva o rótulo component.
func New(component, version string) *Registry {
	reg := prometheus.NewRegistry()
	r := &Registry{reg: reg, add: prometheus.WrapRegistererWith(prometheus.Labels{"component": component}, reg), start: time.Now()}
	r.add.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: prefix + "build_info", Help: "Versão em execução; o valor é sempre 1."}, []string{"version"})
	info.WithLabelValues(version).Set(1)
	r.add.MustRegister(info)
	return r
}

// Counter conta eventos.
type Counter struct {
	vec    *prometheus.CounterVec
	labels []Label
}

// Counter cria um contador. Todas as séries nascem em zero: assim, a primeira
// falha já aparece como aumento.
func (r *Registry) Counter(name, help string, labels ...Label) *Counter {
	c := &Counter{prometheus.NewCounterVec(prometheus.CounterOpts{Name: prefix + name, Help: help}, names(labels)), labels}
	r.add.MustRegister(c.vec)
	each(labels, nil, func(values []string) { c.vec.WithLabelValues(values...) })
	return c
}

// each percorre as combinações dos valores aceitos.
func each(labels []Label, values []string, fn func([]string)) {
	if len(labels) == 0 {
		fn(values)
		return
	}
	for _, v := range labels[0].Values {
		each(labels[1:], append(slices.Clone(values), v), fn)
	}
}

// Inc soma um.
func (c *Counter) Inc(values ...string) { c.vec.WithLabelValues(accept(c.labels, values)...).Inc() }

// Durations mede quanto algo leva.
type Durations struct {
	vec    *prometheus.HistogramVec
	labels []Label
}

// Durations cria um histograma em segundos, com estes limites.
func (r *Registry) Durations(name, help string, buckets []float64, labels ...Label) *Durations {
	d := &Durations{prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: prefix + name, Help: help, Buckets: buckets}, names(labels)), labels}
	r.add.MustRegister(d.vec)
	return d
}

// Observe registra uma duração.
func (d *Durations) Observe(took time.Duration, values ...string) {
	d.vec.WithLabelValues(accept(d.labels, values)...).Observe(took.Seconds())
}

// Gauge publica o valor que read devolver na hora de cada coleta.
func (r *Registry) Gauge(name, help string, read func() float64) {
	r.add.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: prefix + name, Help: help}, read))
}

// Routines acompanha as rotinas periódicas de um processo.
type Routines struct {
	last     *prometheus.GaugeVec
	failures *Counter
	label    Label
}

// Routines cria o acompanhamento destas rotinas. A hora da última rodada boa
// começa na partida do processo: uma rotina que nunca funciona também envelhece.
func (r *Registry) Routines(routines ...string) *Routines {
	label := Label{"routine", routines}
	out := &Routines{
		last: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: prefix + "routine_last_success_timestamp_seconds",
			Help: "Quando a rotina periódica terminou bem pela última vez (ou quando o processo subiu).",
		}, []string{label.Name}),
		failures: r.Counter("routine_failures_total", "Rodadas de uma rotina periódica que falharam.", label),
		label:    label,
	}
	r.add.MustRegister(out.last)
	for _, name := range routines {
		out.last.WithLabelValues(name).Set(float64(r.start.Unix()))
	}
	return out
}

// Done registra o fim de uma rodada.
func (r *Routines) Done(name string, err error) {
	if err != nil {
		r.failures.Inc(name)
		return
	}
	r.last.WithLabelValues(r.label.accept(name)).SetToCurrentTime()
}

// Sample é uma medida lida na hora da coleta.
type Sample struct {
	Name   string
	Value  float64
	Labels []string
}

// Family descreve as medidas de um nome.
type Family struct {
	Name, Help string
	Labels     []Label
	// Total marca um valor que só cresce.
	Total bool
}

// Read publica o que read devolver a cada coleta. O que ela não conseguir ler
// fica de fora: um valor velho enganaria mais que a falta dele.
func (r *Registry) Read(families []Family, read func() []Sample) {
	c := &reader{read: read, families: map[string]readFamily{}}
	for _, f := range families {
		kind := prometheus.GaugeValue
		if f.Total {
			kind = prometheus.CounterValue
		}
		c.families[f.Name] = readFamily{f, kind, prometheus.NewDesc(prefix+f.Name, f.Help, names(f.Labels), nil)}
	}
	r.add.MustRegister(c)
}

type readFamily struct {
	Family
	kind prometheus.ValueType
	desc *prometheus.Desc
}

type reader struct {
	mu       sync.Mutex
	read     func() []Sample
	families map[string]readFamily
}

func (c *reader) Describe(out chan<- *prometheus.Desc) {
	for _, f := range c.families {
		out <- f.desc
	}
}

func (c *reader) Collect(out chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()
	type series struct {
		family readFamily
		values []string
		sum    float64
	}
	// Dois valores fora da lista caem na mesma série: eles são somados.
	all := map[string]*series{}
	for _, s := range c.read() {
		f, ok := c.families[s.Name]
		if !ok {
			continue
		}
		values := accept(f.Labels, s.Labels)
		key := s.Name
		for _, v := range values {
			key += "\x00" + v
		}
		if all[key] == nil {
			all[key] = &series{family: f, values: values}
		}
		all[key].sum += s.Value
	}
	for _, s := range all {
		out <- prometheus.MustNewConstMetric(s.family.desc, s.family.kind, s.sum, s.values...)
	}
}
