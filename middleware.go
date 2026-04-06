package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const statusClientClosedRequest = 499

// corsMiddleware CORS 中间件
func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}

// errorHandlingMiddleware 错误处理中间件
func errorHandlingMiddleware() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		if cause := cancellationCause(c.Request.Context(), recovered); cause != nil {
			abortCanceledRequest(c, cause)
			return
		}

		logrus.Errorf("服务器内部错误: %v, path: %s", recovered, c.Request.URL.Path)
		logrus.Errorf("Stack trace:\n%s", debug.Stack())

		respondError(c, http.StatusInternalServerError, "INTERNAL_ERROR",
			"服务器内部错误", recovered)
	})
}

func cancellationCause(ctx context.Context, value any) error {
	if ctx != nil {
		if err := ctx.Err(); isCancellationError(err) {
			return err
		}
	}

	switch v := value.(type) {
	case nil:
		return nil
	case error:
		if isCancellationError(v) {
			return v
		}
		return cancellationCause(nil, v.Error())
	case string:
		msg := strings.ToLower(v)
		switch {
		case strings.Contains(msg, "context canceled"):
			return context.Canceled
		case strings.Contains(msg, "deadline exceeded"):
			return context.DeadlineExceeded
		default:
			return nil
		}
	default:
		return cancellationCause(nil, fmt.Sprint(v))
	}
}

func isCancellationError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func cancellationStatusCode(cause error) int {
	if errors.Is(cause, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return statusClientClosedRequest
}

func abortCanceledRequest(c *gin.Context, cause error) {
	if cause == nil {
		cause = context.Canceled
	}

	logrus.Infof("%s %s canceled: %v", c.Request.Method, c.Request.URL.Path, cause)

	if c.Writer.Written() {
		c.Abort()
		return
	}

	c.AbortWithStatus(cancellationStatusCode(cause))
}
