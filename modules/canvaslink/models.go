package canvaslink

// Code is a one-time canvas link authorization code. Only the SHA-256 of the
// code is stored; the raw value exists in the browser redirect and the single
// server-to-server exchange. UsedAt is zero until the code is redeemed.
type Code struct {
	CodeHash       string `gorm:"column:code_hash;primaryKey;type:varchar(64)"`
	UserId         int    `gorm:"column:user_id;not null"`
	SessionVersion int64  `gorm:"column:session_version;not null;default:0"`
	AuthVersion    int64  `gorm:"column:auth_version;not null;default:0"`
	SessionID      string `gorm:"column:session_id;type:varchar(64);not null;default:''"`
	RedirectURI    string `gorm:"column:redirect_uri;type:varchar(2048);not null"`
	ExpiresAt      int64  `gorm:"column:expires_at;not null;index"`
	UsedAt         int64  `gorm:"column:used_at;not null;default:0"`
	CreatedAt      int64  `gorm:"column:created_at;not null;autoCreateTime:false"`
}

func (Code) TableName() string { return "canvas_link_codes" }

// Binding records the API token issued to a member for the canvas site. It is
// written in the same transaction as the token, and rewritten when a deleted
// token is replaced.
type Binding struct {
	UserId    int   `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	TokenId   int   `gorm:"column:token_id;not null;default:0"`
	CreatedAt int64 `gorm:"column:created_at;not null;autoCreateTime:false"`
	UpdatedAt int64 `gorm:"column:updated_at;not null;autoUpdateTime:false"`
}

func (Binding) TableName() string { return "canvas_link_bindings" }

// TextBinding records the member's second canvas token, limited to the
// configured text models. It mirrors Binding in its own table so the existing
// single-column primary key and older binaries are left untouched.
type TextBinding struct {
	UserId    int   `gorm:"column:user_id;primaryKey;autoIncrement:false"`
	TokenId   int   `gorm:"column:token_id;not null;default:0"`
	CreatedAt int64 `gorm:"column:created_at;not null;autoCreateTime:false"`
	UpdatedAt int64 `gorm:"column:updated_at;not null;autoUpdateTime:false"`
}

func (TextBinding) TableName() string { return "canvas_link_text_bindings" }
