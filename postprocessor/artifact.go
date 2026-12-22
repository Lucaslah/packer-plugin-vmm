package postprocessor

import (
	"fmt"
	"os"
)

const BuilderID = "vmm.post-processor.vmm"

type Artifact struct {
	Path    string
	Grains  int
	Size    int64
	ImageID string
}

func (a *Artifact) BuilderId() string {
	return BuilderID
}

func (a *Artifact) Files() []string {
	return []string{a.Path}
}

func (a *Artifact) Id() string {
	if a.ImageID != "" {
		return a.ImageID
	}
	return a.Path
}

func (a *Artifact) String() string {
	if a.ImageID != "" {
		return fmt.Sprintf("VMM image %s uploaded as %s", a.Path, a.ImageID)
	}
	return fmt.Sprintf("VMM image %s (%d grains, %d bytes)", a.Path, a.Grains, a.Size)
}

func (a *Artifact) State(name string) any {
	if name == "vmm.image_id" {
		return a.ImageID
	}
	return nil
}

func (a *Artifact) Destroy() error {
	return os.Remove(a.Path)
}
