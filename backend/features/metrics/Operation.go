package metrics

import (
	"context"
	"fmt"
	"runtime/debug"
	"strconv"
	"time"
)

// OperationVec measures work of one kind that begins and ends, such as a
// request or a command, in four metrics:
//
//	<name>_total{<labels>, outcome}     how many, by how they ended
//	<name>_seconds{<first label>}       how long they took, a histogram
//	<name>_tenant_total{tenant}         how many, for whom
//	<name>_tenant_seconds_total{tenant} and their time together
//
// The time's spread is kept per kind of work and only sums per tenant,
// since both together would be a series for every pair of them.
type OperationVec struct {
	total, tenants, tenantSeconds *CounterVec
	seconds                       *HistogramVec
}

// Operation declares the four. what names the work in the plural, as in
// "Commands decided"; labels are the kinds of it, the first the one its
// time is kept by. outcome is added after them: "ok", or why not.
func Operation(name, what string, labels ...string) *OperationVec {
	first := labels[:min(len(labels), 1)]
	return &OperationVec{
		total:         Counter(name+"_total", what+", by how they ended (outcome: ok, or why not).", append(append([]string{}, labels...), "outcome")...),
		seconds:       Histogram(name+"_seconds", what+": how long they took.", first...),
		tenants:       Counter(name+"_tenant_total", what+", by tenant.", "tenant"),
		tenantSeconds: Counter(name+"_tenant_seconds_total", what+": the time they took together, by tenant.", "tenant"),
	}
}

// Done measures one that began at start, for tenant (0: nobody's in
// particular); values are its labels' in the declaration's order.
func (o *OperationVec) Done(start time.Time, tenant uint64, outcome string, values ...string) {
	o.Took(time.Since(start), tenant, outcome, values...)
}

// Took is Done for work whose time is known.
func (o *OperationVec) Took(d time.Duration, tenant uint64, outcome string, values ...string) {
	t := Tenant(tenant)
	s := d.Seconds()
	o.seconds.Observe(s, values[:min(len(values), 1)]...)
	o.total.Inc(append(append(make([]string, 0, 4), values...), outcome)...)
	o.tenants.Inc(t)
	o.tenantSeconds.Add(s, t)
}

// Tenant is a tenant's id as a label's value; none's is empty, which is
// the same as having no such label.
func Tenant(id uint64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

var panics = Counter("axiom_panics_total", "Faults in our code that stopped a piece of work and were caught, by where.", "type")

// Panicked counts a panic caught in a deferred recover, and logs it with
// its stack. where is the kind of work, one of a few (request, tool,
// connector, graph, collector); what names it, for the log.
func Panicked(ctx context.Context, where, what string, r any) {
	panics.Inc(where)
	log.With("stack", string(debug.Stack())).Error(ctx, fmt.Errorf("%v", r), "%s %s panicked", where, what)
}
