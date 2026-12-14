package transfer

import "wisp/internal/trust"

type Header struct {
	ReactionVersion uint64   `json:"reaction_version,omitempty"`
	RequireAck      bool     `json:"require_ack,omitempty"`
	SHA256          string   `json:"sha256,omitempty"`
	Type            string   `json:"type"`
	Name            string   `json:"name,omitempty"`
	Size            int64    `json:"size,omitempty"`
	Content         string   `json:"content,omitempty"`
	MessageID       string   `json:"msg_id,omitempty"`
	Timestamp       int64    `json:"ts,omitempty"`
	SenderName      string   `json:"sender_name,omitempty"`
	ReplyToID       string   `json:"reply_to_id,omitempty"`
	ReplyToText     string   `json:"reply_to_text,omitempty"`
	ReadMsgIDs      []string `json:"read_msg_ids,omitempty"`

	GroupID string `json:"group_id,omitempty"`

	Attestation *trust.Attestation `json:"attestation,omitempty"`
}

type Response struct {
	Offset int64  `json:"offset,omitempty"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Path   string `json:"path,omitempty"`
}
