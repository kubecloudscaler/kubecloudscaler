//go:build ignore

// helm-extra-volumes restores Helm extraVolumes after helmify regenerates the chart
// from kustomize. Helmify copies concrete Deployment volumes and cannot emit these values.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const extraValues = "extraVolumes: []\nextraVolumeMounts: []\n"

const extraVolumeMounts = `        {{- with .Values.extraVolumeMounts }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
`

const extraVolumes = `      {{- with .Values.extraVolumes }}
      {{- toYaml . | nindent 6 }}
      {{- end }}
`

func main() {
	chartDir := "helm"
	if len(os.Args) > 1 {
		chartDir = os.Args[1]
	}
	if err := patchValues(filepath.Join(chartDir, "values.yaml")); err != nil {
		fatal(err)
	}
	if err := patchDeployment(filepath.Join(chartDir, "templates", "deployment.yaml")); err != nil {
		fatal(err)
	}
}

func patchValues(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(data)
	if strings.Contains(text, "\nextraVolumes:") || strings.HasPrefix(text, "extraVolumes:") {
		return nil
	}
	const marker = "kubernetesClusterDomain:"
	if !strings.Contains(text, marker) {
		return fmt.Errorf("%s: missing %s", path, marker)
	}
	text = strings.Replace(text, marker, extraValues+marker, 1)
	return os.WriteFile(path, []byte(text), 0o644)
}

func patchDeployment(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := string(data)
	if !strings.Contains(text, ".Values.extraVolumeMounts") {
		const mount = `          name: webhook-certs
          readOnly: true
`
		if !strings.Contains(text, mount) {
			return fmt.Errorf("%s: missing webhook volumeMounts", path)
		}
		text = strings.Replace(text, mount, mount+extraVolumeMounts, 1)
	}
	if !strings.Contains(text, ".Values.extraVolumes") {
		const volume = `          secretName: webhook-server-cert
`
		if !strings.Contains(text, volume) {
			return fmt.Errorf("%s: missing webhook volumes", path)
		}
		text = strings.Replace(text, volume, volume+extraVolumes, 1)
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "helm-extra-volumes: %v\n", err)
	os.Exit(1)
}
