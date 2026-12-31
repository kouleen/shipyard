package model

import "time"

// AuthUser 面板管理员账号；当前只保留一个管理员，密码以 bcrypt 哈希存储。
type AuthUser struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	Username     string    `gorm:"uniqueIndex;size:64;not null" json:"username"`
	PasswordHash string    `gorm:"size:255;not null" json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// TableName 显式指定表名。
func (AuthUser) TableName() string { return "auth_users" }
