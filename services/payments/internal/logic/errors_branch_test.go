package logic

// errors.go 剩余分支：ErrorHandler 对非 apiError 兜底（go-zero 默认 400 + 原文），
// 以及 NewAPIError 导出构造。

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestErrorHandler_NonAPIError(t *testing.T) {
	code, msg := ErrorHandler(context.Background(), errors.New("parameter parsing failed"))
	if code != http.StatusBadRequest || msg != "parameter parsing failed" {
		t.Fatalf("ErrorHandler(non-apiError) = (%d,%v), want (400,原文)", code, msg)
	}
}
