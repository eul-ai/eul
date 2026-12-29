package agent

type InboxBatch struct {
	MessageIDs []string
	Text       string
}

type Inbox interface {
	Snapshot() InboxBatch
	Acknowledge(InboxBatch) error
}
