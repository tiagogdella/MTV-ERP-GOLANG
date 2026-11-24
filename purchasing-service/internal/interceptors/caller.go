package interceptors

import "context"

// callInfo é preenchido durante a chamada por interceptors que rodam depois do
// Logging (ex.: o de token de serviço grava quem chamou) e lido pelo Logging no fim.
type callInfo struct {
	caller string
}

type callInfoKey struct{}

func withCallInfo(ctx context.Context) (context.Context, *callInfo) {
	info := &callInfo{}
	return context.WithValue(ctx, callInfoKey{}, info), info
}

// SetCaller registra a identidade do serviço que fez a chamada (sub do token de
// serviço) para aparecer no log da chamada.
func SetCaller(ctx context.Context, caller string) {
	if info, ok := ctx.Value(callInfoKey{}).(*callInfo); ok {
		info.caller = caller
	}
}
