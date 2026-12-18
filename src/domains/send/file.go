package send

import (
	"mime/multipart"
	"os"
)

type FileRequest struct {
	Staged     *os.File `json:"-" form:"-" query:"-"`
	StagedName string   `json:"-" form:"-" query:"-"`
	StreamURL  bool     `json:"-" form:"-" query:"-"`
	BaseRequest
	File           *multipart.FileHeader `json:"file" form:"file"`
	FileURL        *string               `json:"file_url" form:"file_url"`
	MIMEType       string                `json:"mime_type,omitempty" form:"-"` // Explicit type for an inline upload, retained when scheduled.
	Caption        string                `json:"caption" form:"caption"`
	ReplyMessageID *string               `json:"reply_message_id" form:"reply_message_id"`
	Mentions       []string              `json:"mentions,omitempty" form:"mentions"` // Phone numbers/JIDs to mention (ghost mentions)
}
