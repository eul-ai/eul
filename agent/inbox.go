package agent

type InboxBatch struct {
	MessageIDs   []string
	Text         string
	Instructions string
}

type Inbox interface {
	Snapshot() InboxBatch
	Acknowledge(InboxBatch) error
}
