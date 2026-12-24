package compositionresolver

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func observed(p *compositionResolverProcessor) *observer.ObservedLogs {
	core, logs := observer.New(zapcore.DebugLevel)
	p.logger = zap.New(core)
	return logs
}

// A failed resolution is counted under a cause from the fixed list and logged at Info, once per
// interval per cause, saying how many failures the line stands for (#23).
func TestFailureLoggedAtInfoThrottledAndCounted(t *testing.T) {
	m := &stalingMapper{
		known:      map[schema.GroupVersionKind]bool{},
		afterReset: map[schema.GroupVersionKind]bool{},
		hardErr:    errors.New("etcdserver: request timed out"),
	}
	p := newResetProcessor(t, m)
	logs := observed(p)
	clock := time.Unix(1_000_000, 0)
	p.failures.now = func() time.Time { return clock }
	ref := involvedObjectRef{APIVersion: "composition.krateo.io/v1-8-67", Kind: "BuilderPublish", Name: "x", Namespace: "krateo-system", UID: "u"}

	for i := 0; i < 5; i++ {
		p.resolveFromK8s(context.Background(), ref)
	}
	if got := p.failures.count(causeNoMapping); got != 5 {
		t.Fatalf("no_mapping count = %d, want 5 (every failure is counted, only the line is throttled)", got)
	}
	lines := logs.FilterMessageSnippet("could not resolve").All()
	if len(lines) != 1 {
		t.Fatalf("log lines = %d, want 1 within one interval", len(lines))
	}
	if lines[0].Level != zapcore.InfoLevel {
		t.Errorf("level = %v, want Info (the collector runs at Info; Debug is never seen)", lines[0].Level)
	}
	if lines[0].ContextMap()["cause"] != causeNoMapping || lines[0].ContextMap()["failures_since_last_line"] != int64(1) {
		t.Errorf("fields = %v, want cause=no_mapping and failures_since_last_line=1", lines[0].ContextMap())
	}

	clock = clock.Add(failureLogInterval + time.Second)
	p.resolveFromK8s(context.Background(), ref)
	lines = logs.FilterMessageSnippet("could not resolve").All()
	if len(lines) != 2 {
		t.Fatalf("log lines = %d after the interval, want 2", len(lines))
	}
	if got := lines[1].ContextMap()["failures_since_last_line"]; got != int64(5) {
		t.Errorf("failures_since_last_line = %v, want 5 (the 4 suppressed ones and this one)", got)
	}
	if got := p.failures.count(causeNoMapping); got != 6 {
		t.Errorf("no_mapping count = %d, want 6", got)
	}
}

// An object that is gone is counted as not_found and logged too: events about deleted objects are
// expected, but the line and the cause tell them apart from a broken resolver.
func TestFailureGetNotFound(t *testing.T) {
	p := newTestProcessor(t, []schema.GroupVersionKind{{Group: "", Version: "v1", Kind: "Pod"}})
	logs := observed(p)
	got := p.resolveFromK8s(context.Background(), involvedObjectRef{APIVersion: "v1", Kind: "Pod", Name: "gone", Namespace: "ns", UID: "u"})
	if got != (resolution{}) {
		t.Fatalf("resolution = %+v, want empty", got)
	}
	if p.failures.count(causeNotFound) != 1 || p.failures.count(causeNoMapping) != 0 {
		t.Errorf("counts not_found=%d no_mapping=%d, want 1 and 0", p.failures.count(causeNotFound), p.failures.count(causeNoMapping))
	}
	if n := len(logs.FilterField(zap.String("cause", causeNotFound)).All()); n != 1 {
		t.Errorf("log lines with cause not_found = %d, want 1", n)
	}
}

// A success counts nothing and logs nothing.
func TestNoFailureOnSuccess(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "composition.krateo.io", Version: "v1alpha1", Kind: "FireworksApp"}
	obj := newUnstructured("composition.krateo.io/v1alpha1", "FireworksApp", "ns", "a", "uid-1", map[string]interface{}{"krateo.io/composition-id": "cid"})
	p := newTestProcessor(t, []schema.GroupVersionKind{gvk}, obj)
	logs := observed(p)
	p.resolveFromK8s(context.Background(), involvedObjectRef{APIVersion: "composition.krateo.io/v1alpha1", Kind: "FireworksApp", Name: "a", Namespace: "ns", UID: "uid-1"})
	for _, c := range failureCauses {
		if p.failures.count(c) != 0 {
			t.Errorf("cause %s counted %d on a success", c, p.failures.count(c))
		}
	}
	if logs.Len() != 0 {
		t.Errorf("logged %d lines on a success, want 0", logs.Len())
	}
}

func TestCauseOfGet(t *testing.T) {
	gr := schema.GroupResource{Resource: "pods"}
	for _, c := range []struct {
		err  error
		want string
	}{
		{apierrors.NewNotFound(gr, "x"), causeNotFound},
		{apierrors.NewForbidden(gr, "x", errors.New("no")), causeForbidden},
		{apierrors.NewUnauthorized("no"), causeForbidden},
		{errors.New("context deadline exceeded"), causeGetError},
		{apierrors.NewTimeoutError("slow", 1), causeGetError},
	} {
		if got := causeOfGet(c.err); got != c.want {
			t.Errorf("causeOfGet(%v) = %s, want %s", c.err, got, c.want)
		}
	}
}

// The causes are a fixed list and every one has a counter, so the metric's label set never grows.
func TestFailureCausesFixedAndRegistered(t *testing.T) {
	s := newFailureStats()
	if len(s.counts) != len(failureCauses) || len(failureCauses) != 4 {
		t.Fatalf("causes = %d counters for %d causes, want 4 and 4", len(s.counts), len(failureCauses))
	}
	if err := s.register(noop.NewMeterProvider()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := s.register(nil); err != nil {
		t.Fatalf("register(nil) = %v, want nil (no meter provider: nothing exported, still counted)", err)
	}
}
