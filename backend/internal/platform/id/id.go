// Package id 提供 UUIDv7 生成封装。
package id

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Generator UUIDv7 生成器。
type Generator struct{}

// NewGenerator 创建使用真实时钟的生成器。
func NewGenerator() *Generator {
	return &Generator{}
}

// New 生成一个 RFC 9562 UUIDv7。
func (g *Generator) New() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("id: 生成 UUIDv7 失败: %w", err)
	}
	return id, nil
}

// NewString 生成 UUIDv7 字符串。
func (g *Generator) NewString() (string, error) {
	id, err := g.New()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// TimestampOf 提取 UUIDv7 中编码的毫秒时间戳。
func TimestampOf(id uuid.UUID) time.Time {
	ms := uint64(id[0])<<40 | uint64(id[1])<<32 | uint64(id[2])<<24 |
		uint64(id[3])<<16 | uint64(id[4])<<8 | uint64(id[5])
	return time.UnixMilli(int64(ms)).UTC()
}
