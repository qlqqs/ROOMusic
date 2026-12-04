package operations

import "context"

type entryOriginKey struct{}

// WithEntryOrigin 保留管家工具经内部 HTTP 入口执行时的来源。
func WithEntryOrigin(ctx context.Context, origin Origin) context.Context {
	return context.WithValue(ctx, entryOriginKey{}, origin)
}
func EntryOrigin(ctx context.Context) *Origin {
	if origin, ok := ctx.Value(entryOriginKey{}).(Origin); ok {
		return &origin
	}
	if HasReviewOrigin(ctx) {
		return &Origin{Source: "chat"}
	}
	return &Origin{Source: "web"}
}

type reviewOriginKey struct{}
type reviewOrigin struct{ ID, Decision string }

// WithReviewOrigin 由后端装配层补充审查来源，不改变指纹或执行权限。
func WithReviewOrigin(ctx context.Context, id, decision string) context.Context {
	return context.WithValue(ctx, reviewOriginKey{}, reviewOrigin{ID: id, Decision: decision})
}

// HasReviewOrigin 报告后端入口是否已附加审查来源。
func HasReviewOrigin(ctx context.Context) bool {
	_, ok := ctx.Value(reviewOriginKey{}).(reviewOrigin)
	return ok
}
