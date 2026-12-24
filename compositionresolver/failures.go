package compositionresolver

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

// The causes a failed resolution is counted under. A FIXED list: the metric label never
// carries a name, a namespace or an error text.
const (
	causeNoMapping = "no_mapping" // the involvedObject's kind/version is not served (even after one re-discovery)
	causeNotFound  = "not_found"  // the object is gone (an event about a deleted object: expected)
	causeForbidden = "forbidden"  // the collector may not read the object: a broken ClusterRole, not a normal case
	causeGetError  = "get_error"  // any other error from the GET (timeout, apiserver down)
)

var failureCauses = []string{causeNoMapping, causeNotFound, causeForbidden, causeGetError}

// failureLogInterval is the least time between two log lines of the same cause. A resolution
// failure is per event and a busy cluster has thousands, so each line says how many it stands for.
const failureLogInterval = time.Minute

// failureStats counts failed resolutions per cause and rate-limits the log line per cause.
// Before it, both failure paths logged at Debug, which the collector's default level never
// emits: a resolver that failed for every event (#22) looked the same as an object that has
// no composition, for days (#23).
type failureStats struct {
	counts map[string]*atomic.Int64 // fixed keys, built once: reads need no lock

	mu         sync.Mutex
	lastLogged map[string]time.Time
	suppressed map[string]int64
	now        func() time.Time
}

func newFailureStats() *failureStats {
	s := &failureStats{
		counts:     map[string]*atomic.Int64{},
		lastLogged: map[string]time.Time{},
		suppressed: map[string]int64{},
		now:        time.Now,
	}
	for _, c := range failureCauses {
		s.counts[c] = new(atomic.Int64)
	}
	return s
}

// record counts one failure and reports whether its log line should be written now, with the
// number of failures of that cause since the last line (this one included).
func (s *failureStats) record(cause string) (logNow bool, represents int64) {
	s.counts[cause].Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.suppressed[cause]++
	if t, ok := s.lastLogged[cause]; ok && s.now().Sub(t) < failureLogInterval {
		return false, 0
	}
	s.lastLogged[cause] = s.now()
	n := s.suppressed[cause]
	s.suppressed[cause] = 0
	return true, n
}

func (s *failureStats) count(cause string) int64 { return s.counts[cause].Load() }

// register exposes the counts as compositionresolver_resolution_failures{cause}. An observable
// counter reads the same atomics the tests read, so the exported value and the tested value
// cannot differ.
func (s *failureStats) register(mp metric.MeterProvider) error {
	if mp == nil {
		return nil
	}
	_, err := mp.Meter("compositionresolver").Int64ObservableCounter(
		"compositionresolver_resolution_failures",
		metric.WithDescription("Events whose involvedObject could not be resolved, by cause. A missing label does not tell a failure from an object that has no composition; this does."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			for _, c := range failureCauses {
				o.Observe(s.count(c), metric.WithAttributes(attribute.String("cause", c)))
			}
			return nil
		}),
	)
	return err
}

// causeOfGet maps the error of the GET to a cause from the fixed list.
func causeOfGet(err error) string {
	switch {
	case apierrors.IsNotFound(err):
		return causeNotFound
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return causeForbidden
	default:
		return causeGetError
	}
}

// logFailure counts a failure and writes its line (Info, throttled per cause).
func (p *compositionResolverProcessor) logFailure(cause, msg string, fields ...zap.Field) {
	logNow, n := p.failures.record(cause)
	if !logNow {
		return
	}
	p.logger.Info(msg, append(fields, zap.String("cause", cause), zap.Int64("failures_since_last_line", n))...)
}
