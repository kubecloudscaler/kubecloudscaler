//go:build ignore

// helm-extra-volumes restores Helm extraVolumes after helmify regenerates the chart
// from kustomize. Helmify copies concrete Deployment volumes and cannot emit these values.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

type insertion struct {
	present string // skip when the file already contains this
	anchor  string // insert snippet next to this text
	before  bool   // insert before anchor instead of after
	snippet string
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("helm-extra-volumes: ")
	chartDir := "helm"
	if len(os.Args) > 1 {
		chartDir = os.Args[1]
	}
	if err := patch(filepath.Join(chartDir, "values.yaml"), insertion{
		present: "\nextraVolumes:",
		anchor:  "kubernetesClusterDomain:",
		before:  true,
		snippet: "extraVolumes: []\nextraVolumeMounts: []\n",
	}); err != nil {
		log.Fatal(err)
	}
	if err := patch(filepath.Join(chartDir, "templates", "deployment.yaml"), insertion{
		present: ".Values.extraVolumeMounts",
		anchor:  "          name: webhook-certs\n          readOnly: true\n",
		snippet: withValues("extraVolumeMounts", 8),
	}, insertion{
		present: ".Values.extraVolumes",
		anchor:  "          secretName: webhook-server-cert\n",
		snippet: withValues("extraVolumes", 6),
	}); err != nil {
		log.Fatal(err)
	}
}

func withValues(key string, indent int) string {
	pad := strings.Repeat(" ", indent)
	return fmt.Sprintf("%[1]s{{- with .Values.%[2]s }}\n%[1]s{{- toYaml . | nindent %[3]d }}\n%[1]s{{- end }}\n", pad, key, indent)
}

func patch(path string, inserts ...insertion) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(data)
	for _, in := range inserts {
		if strings.Contains("\n"+text, in.present) {
			continue
		}
		if !strings.Contains(text, in.anchor) {
			return fmt.Errorf("%s: missing anchor %q", path, in.anchor)
		}
		replacement := in.anchor + in.snippet
		if in.before {
			replacement = in.snippet + in.anchor
		}
		text = strings.Replace(text, in.anchor, replacement, 1)
	}
	return os.WriteFile(path, []byte(text), 0o644)
}
