package service

import "context"

// RequestTurnAggregationError 仅携带安全计数，禁止保存正文、记录标识和数据库原始错误。
type RequestTurnAggregationError struct {
	Failed       int
	Timeout      int
	Canceled     int
	Database     int
	LeaseRelease int
}

// Error 返回固定说明，日志只允许另外记录白名单计数。
func (e *RequestTurnAggregationError) Error() string {
	return "request turn aggregation failed"
}

// Is 保留调用方识别取消或超时的能力，同时不持有数据库原始错误。
func (e *RequestTurnAggregationError) Is(target error) bool {
	return target == context.DeadlineExceeded && e.Timeout > 0 || target == context.Canceled && e.Canceled > 0
}
