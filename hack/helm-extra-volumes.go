//go:build ignore

// helm-extra-volumes restores the Helm-only extraVolumes and extraVolumeMounts values
// (values.yaml keys and Deployment template blocks) after helmify regenerates the chart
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
	anchor  string // first occurrence gets the snippet; error if absent
	before  bool   // insert before anchor instead of after
	snippet string // text inserted verbatim
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("helm-extra-volumes: ")
	chartDir := "helm"
	if len(os.Args) > 1 {
		chartDir = os.Args[1]
	}
	if err := patch(filepath.Join(chartDir, "values.yaml"), insertion{
		// Leading "\n" pins the anchor to a top-level key.
		anchor:  "\nkubernetesClusterDomain:",
		before:  true,
		snippet: "\nextraVolumes: []\nextraVolumeMounts: []",
	}); err != nil {
		log.Fatal(err)
	}
	if err := patch(filepath.Join(chartDir, "templates", "deployment.yaml"), insertion{
		anchor:  "          name: webhook-certs\n          readOnly: true\n",
		snippet: withValues("extraVolumeMounts", 8),
	}, insertion{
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

// patch inserts each snippet at its anchor. A snippet already in place is skipped;
// a snippet found anywhere else means the anchor drifted, which is an error.
func patch(path string, inserts ...insertion) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	text := string(data)
	for _, in := range inserts {
		patched := in.anchor + in.snippet
		if in.before {
			patched = in.snippet + in.anchor
		}
		switch {
		case strings.Contains(text, patched):
			continue
		case strings.Contains(text, in.snippet):
			return fmt.Errorf("%s: snippet present but not at anchor %q", path, in.anchor)
		case !strings.Contains(text, in.anchor):
			return fmt.Errorf("%s: missing anchor %q", path, in.anchor)
		}
		text = strings.Replace(text, in.anchor, patched, 1)
		log.Printf("%s: inserted at %q", path, strings.TrimSpace(in.anchor))
	}
	if text == string(data) {
		return nil
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
