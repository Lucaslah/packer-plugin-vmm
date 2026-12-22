package chroot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type partition struct {
	Node  string `json:"node"`
	Start int64  `json:"start"`
	Size  int64  `json:"size"`
	UUID  string `json:"uuid"`
	Name  string `json:"name"`
}

type partitionTable struct {
	Label      string      `json:"label"`
	SectorSize int64       `json:"sectorsize"`
	Partitions []partition `json:"partitions"`
}

func readPartitionTable(ctx context.Context, disk string) (*partitionTable, error) {
	output, err := run(ctx, "sfdisk", "--json", disk)
	if err != nil {
		return nil, err
	}
	return parsePartitionTable(output)
}

func parsePartitionTable(output string) (*partitionTable, error) {
	var document struct {
		Table partitionTable `json:"partitiontable"`
	}
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		return nil, err
	}
	if len(document.Table.Partitions) == 0 {
		return nil, errors.New("the disk has no partitions")
	}
	if document.Table.SectorSize == 0 {
		document.Table.SectorSize = 512
	}
	return &document.Table, nil
}

func (t *partitionTable) root() partition {
	root := t.Partitions[0]
	for _, candidate := range t.Partitions {
		if candidate.Size > root.Size {
			root = candidate
		}
	}
	return root
}

func (t *partitionTable) growableRoot() (partition, error) {
	root := t.root()
	for _, other := range t.Partitions {
		if other.Start > root.Start {
			return partition{}, fmt.Errorf("the root partition %s cannot grow because %s follows it", root.Node, other.Node)
		}
	}
	return root, nil
}

func growRootPartition(ctx context.Context, disk string) error {
	table, err := readPartitionTable(ctx, disk)
	if err != nil {
		return err
	}
	root, err := table.growableRoot()
	if err != nil {
		return err
	}
	if table.Label == "gpt" {
		if _, err := run(ctx, "sfdisk", "--quiet", "--relocate", "gpt-bak-std", disk); err != nil {
			return err
		}
	}
	command := exec.CommandContext(ctx, "sfdisk", "--quiet", "-N", strings.TrimPrefix(root.Node, disk), disk)
	command.Stdin = strings.NewReader(", +\n")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("growing %s: %w: %s", root.Node, err, output)
	}
	return nil
}

type filesystem struct {
	partition
	offset int64
	size   int64
	kind   string
	uuid   string
	label  string
}

func probeFilesystem(ctx context.Context, disk string, table *partitionTable, p partition) (*filesystem, error) {
	fs := &filesystem{partition: p, offset: p.Start * table.SectorSize, size: p.Size * table.SectorSize}
	output, err := run(ctx, "blkid", "--probe", "--output", "export",
		"--offset", strconv.FormatInt(fs.offset, 10), "--size", strconv.FormatInt(fs.size, 10), disk)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 2 {
		return fs, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "TYPE":
			fs.kind = value
		case "UUID":
			fs.uuid = value
		case "LABEL":
			fs.label = value
		}
	}
	return fs, nil
}

func (f *filesystem) matches(spec string) bool {
	key, value, _ := strings.Cut(spec, "=")
	switch key {
	case "UUID":
		return strings.EqualFold(f.uuid, value)
	case "LABEL":
		return f.label == value
	case "PARTUUID":
		return strings.EqualFold(f.UUID, value)
	case "PARTLABEL":
		return f.Name == value
	}
	return false
}

type fstabEntry struct {
	spec   string
	target string
}

func parseFstab(content string) []fstabEntry {
	var entries []fstabEntry
	for line := range strings.Lines(content) {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		onDisk := strings.Contains(fields[0], "=") || strings.HasPrefix(fields[0], "/dev/")
		if !onDisk || fields[1] == "/" || fields[2] == "swap" {
			continue
		}
		entries = append(entries, fstabEntry{spec: fields[0], target: fields[1]})
	}
	return entries
}
