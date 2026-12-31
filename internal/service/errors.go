package service

import "errors"

// ErrRunningCannotDelete 进行中的运行记录不允许删除。
var ErrRunningCannotDelete = errors.New("运行中的构建记录不能删除")
