package secrets

import (
	"fmt"
	"os"

	"github.com/brizzbuzz/opnix/internal/config"
)

// OutputAvailability counts primary destinations, not managed aliases.
type OutputAvailability struct {
	Present, Missing, Unknown int
}

// InspectOutputs checks file presence without opening contents or preparing
// directories. Unresolvable paths and unsupported destinations remain unknown.
func InspectOutputs(cfg *config.Config, outputDir string) OutputAvailability {
	p := NewProcessorWithConfig(nil, outputDir, cfg.PathTemplate, cfg.Defaults)
	var files OutputAvailability
	for i, secret := range cfg.Secrets {
		path, err := p.resolveSecretPathWithTemplate(secret, fmt.Sprintf("secret[%d]", i))
		if err != nil {
			files.Unknown++
			continue
		}
		_, existing, err := ordinaryDestination(path)
		switch {
		case err != nil:
			files.Unknown++
		case existing == nil:
			files.Missing++
		default:
			files.Present++
		}
	}
	for _, template := range cfg.Templates {
		path := p.resolveSecretPath(template.Path, template.Name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			files.Missing++
			continue
		}
		if err == nil {
			_, err = checkOutputFile(path, info)
		}
		if err != nil {
			files.Unknown++
		} else {
			files.Present++
		}
	}
	return files
}
