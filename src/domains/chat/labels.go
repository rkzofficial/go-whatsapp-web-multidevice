package chat

type ContactLabel struct {
	JID   string `json:"jid"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type LabelRequest struct {
	ContactLabel
	Remove bool
}

type LabelQuery struct {
	JID, Search   string
	Limit, Offset int
}
