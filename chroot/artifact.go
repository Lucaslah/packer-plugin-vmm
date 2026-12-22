package chroot

import (
	"fmt"
	"os"
)

const BuilderID = "vmm.builder.chroot"

type Artifact struct {
	directory string
	disk      string
	state     map[string]any
}

func (a *Artifact) BuilderId() string {
	return BuilderID
}

func (a *Artifact) Files() []string {
	return []string{a.disk}
}

func (a *Artifact) Id() string {
	return a.disk
}

func (a *Artifact) String() string {
	return fmt.Sprintf("Raw disk %s", a.disk)
}

func (a *Artifact) State(name string) any {
	return a.state[name]
}

func (a *Artifact) Destroy() error {
	return os.RemoveAll(a.directory)
}
