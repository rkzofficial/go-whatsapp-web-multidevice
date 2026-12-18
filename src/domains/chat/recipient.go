package chat

type SaveContactRequest struct {
	Phone, Name, FirstName string
	AccountWide, Phonebook bool
}
type Recipient struct {
	JID     string `json:"jid"`
	Name    string `json:"name"`
	Matched string `json:"matched"`
	Exact   bool   `json:"exact"`
}
