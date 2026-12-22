package main

import (
	"fmt"
	"os"

	"github.com/hashicorp/packer-plugin-sdk/plugin"

	"github.com/Lucaslah/packer-plugin-vmm/chroot"
	"github.com/Lucaslah/packer-plugin-vmm/postprocessor"
	"github.com/Lucaslah/packer-plugin-vmm/version"
)

func main() {
	set := plugin.NewSet()
	set.RegisterBuilder("chroot", new(chroot.Builder))
	set.RegisterPostProcessor(plugin.DEFAULT_NAME, new(postprocessor.PostProcessor))
	set.SetVersion(version.PluginVersion)
	if err := set.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
