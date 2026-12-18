package chat

type PruneRequest struct {
	IDs                    []string
	Days                   int
	IncludeActive, Confirm bool
}
type PruneResult struct {
	JID    string `json:"chat_jid"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Last   string `json:"last_message_time"`
}
type RepairRequest struct {
	JID, Mode                           string
	Seconds, Count, Limit, Offset, Wait int
	Preview                             bool
}
type RepairResult struct {
	Anchor   string `json:"before_message_id"`
	Status   string `json:"status"`
	Requests int    `json:"requests_sent"`
}
