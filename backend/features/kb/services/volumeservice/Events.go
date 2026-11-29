package volumeservice

import "github.com/SgtFlame/foundation/backend/features/events"

// FileOp is what happened to a volume file.
type FileOp int

const (
	FileCreated FileOp = iota
	FileChanged
)

// FileEvent tells subscribers (such as the index) that a volume file was
// created or written.
type FileEvent struct {
	Op   FileOp
	File string // absolute path
	// By are the users whose edits a collaboration room's save holds
	// (forge 35b-4), when known
	By []uint64
}

// FileEvents carries FileEvents between the services that write volume files
// and those that react to them.
type FileEvents = *events.Bus[FileEvent]

func NewFileEvents() FileEvents {
	return events.NewBus[FileEvent]()
}
