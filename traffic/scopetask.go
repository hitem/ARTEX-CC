package traffic

// Fork addition: the recording proxy checks a run box's requests against the scope of the run's
// own engagement (from the tagger: the run that owns the client address), not the active one.
// Clients that are not run boxes keep the active engagement's scope.

import "context"

type scopeTaskKey struct{}

func scopeTask(ctx context.Context) int64 {
	id, _ := ctx.Value(scopeTaskKey{}).(int64)
	return id
}

// withRunScope returns ctx carrying the engagement of the run that owns clientIP, if any.
func (t *Traffic) withRunScope(ctx context.Context, ip string) context.Context {
	if t == nil || ip == "" {
		return ctx
	}
	fn := t.tags.fn.Load()
	if fn == nil {
		return ctx
	}
	if task, run := (*fn)(ip); run != "" && task > 0 {
		return context.WithValue(ctx, scopeTaskKey{}, task)
	}
	return ctx
}
