package tool

// Attachment 是供下一次模型请求使用的图片，不参与工具输出编码。
type Attachment struct {
	MIME  string
	Data  []byte `json:"-"`
	Label string
}

// Attach 返回当前调用是否接收了附件。注册表只为能看图的对话接收附件。
func (caller Caller) Attach(a Attachment) bool {
	if caller.attachments == nil {
		return false
	}
	*caller.attachments = append(*caller.attachments, a)
	return true
}
