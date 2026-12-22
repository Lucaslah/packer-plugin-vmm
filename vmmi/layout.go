package vmmi

const (
	Version          = 1
	HeaderSize       = 16
	IndexEntrySize   = 24
	FooterSize       = 104
	MinGrainSize     = 4096
	MaxGrainSize     = 1 << 20
	DefaultGrainSize = 1 << 16
	headerMagic      = "VMMIMAGE"
	footerMagic      = "VMMIFOOT"
)

type Manifest struct {
	VirtualSize  int64             `json:"virtualSize"`
	GrainSize    int               `json:"grainSize"`
	Architecture string            `json:"architecture"`
	Firmware     string            `json:"firmware"`
	Name         *string           `json:"name"`
	Version      *string           `json:"version"`
	Labels       map[string]string `json:"labels"`
	Properties   map[string]string `json:"properties"`
}

type Grain struct {
	Index            int64
	Offset           int64
	CompressedLength int32
	Adler32          uint32
}

type Range struct {
	Offset int64
	Length int64
}
