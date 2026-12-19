package utils

import (
	"encoding/json"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

// ExtractContextMetadata returns persisted reply context as a JSON string.
// Live, sent, and history ingestion share this extraction, including disappearing
// and view-once wrappers. An empty string means no reply context was supplied;
// storage preserves any previously known context when replaying such a message.
func ExtractContextMetadata(msg *waE2E.Message) string {
	return ExtractContextMetadataWithAlbum(msg, "")
}

// ExtractContextMetadataWithAlbum keeps the album parent separate from a quoted message.
func ExtractContextMetadataWithAlbum(msg *waE2E.Message, albumID string) string {
	contextInfo := ExtractContextInfo(UnwrapMessage(msg))
	choices := ReplyChoices(UnwrapMessage(msg))
	if contextInfo.GetStanzaID() == "" && len(choices) == 0 && albumID == "" {
		return ""
	}
	metadata := struct {
		AlbumID         string        `json:"album_id,omitempty"`
		RepliedToID     string        `json:"replied_to_id,omitempty"`
		Choices         []ReplyChoice `json:"choices,omitempty"`
		RepliedToSender string        `json:"replied_to_sender,omitempty"`
	}{AlbumID: albumID, Choices: choices, RepliedToID: contextInfo.GetStanzaID(), RepliedToSender: contextInfo.GetParticipant()}
	// A struct of strings is always JSON-marshalable.
	encoded, _ := json.Marshal(metadata)
	return string(encoded)
}
