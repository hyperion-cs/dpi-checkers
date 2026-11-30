package fullcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	yaml "go.yaml.in/yaml/v3"
)

const (
	version        = 1
	maxReportBytes = 16_777_216
)

var errInvalidOutputFormat = errors.New("fullcheck: invalid output format")

type formatVersion int

func Import(file string) (*ReportDto, error) {
	raw, err := readReport(file)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	var report ReportDto
	if err := json.Unmarshal(raw, &report); err != nil {
		if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
			return nil, fmt.Errorf("fullcheck: decode ALL report: %w", err)
		}
		decoder := yaml.NewDecoder(bytes.NewReader(raw))
		var doc yaml.Node
		if err := decoder.Decode(&doc); err != nil {
			return nil, fmt.Errorf("fullcheck: decode ALL report: %w", err)
		}
		if hasYamlAlias(&doc) {
			return nil, errors.New("fullcheck: YAML aliases are not supported")
		}
		if err := doc.Decode(&report); err != nil {
			return nil, fmt.Errorf("fullcheck: decode ALL report: %w", err)
		}
		var extra yaml.Node
		if err := decoder.Decode(&extra); err != io.EOF {
			if err != nil {
				return nil, fmt.Errorf("fullcheck: decode trailing ALL report data: %w", err)
			}
			return nil, errors.New("fullcheck: report must contain a single document")
		}
	}
	if report.Version == 0 {
		return nil, errors.New("fullcheck: report uses an unversioned format")
	}
	if report.Version != version {
		return nil, fmt.Errorf("fullcheck: unsupported ALL report version %d (expected %d)", report.Version, version)
	}
	for name, section := range report.Webhost {
		if section.Items == nil && !section.FarmTimeout && section.Status == nil {
			delete(report.Webhost, name)
		}
	}
	if !report.HasResults() {
		return nil, errors.New("fullcheck: report contains no checker results")
	}
	return &report, nil
}

// ReportFileName formats the default filename for an exported ALL report.
func ReportFileName(t time.Time, format string) string {
	allCfg := config.Get().All
	return allCfg.Prefix + t.Format(allCfg.TsFormat) + "." + format
}

// WriteFile publishes a complete report and returns the path used. When the
// requested name already exists, a numeric suffix keeps both reports.
func (r *ReportDto) WriteFile(path, format string) (string, error) {
	out, err := r.Encode(format)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".report-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(out)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}

	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for index := 2; ; index++ {
		published, err := publishReport(file.Name(), path, out)
		if err != nil {
			return "", err
		}
		if published {
			return path, nil
		}
		path = fmt.Sprintf("%s-%d%s", stem, index, ext)
	}
}

// Encode serializes a versioned ALL report in a supported export format.
func (r *ReportDto) Encode(format string) ([]byte, error) {
	switch format {
	case "json":
		return json.MarshalIndent(r, "", "  ")
	case "yaml":
		return yaml.Marshal(r)
	default:
		return nil, errInvalidOutputFormat
	}
}

func (v *formatVersion) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != "!!int" {
		return errors.New("fullcheck: report version must be an integer")
	}
	return node.Decode((*int)(v))
}

func readReport(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("fullcheck: read ALL report: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxReportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("fullcheck: read ALL report: %w", err)
	}
	if len(raw) > maxReportBytes {
		return nil, errors.New("fullcheck: report exceeds 16 MiB")
	}
	return raw, nil
}

// hasYamlAlias rejects documents whose aliases could expand far beyond the file size.
func hasYamlAlias(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode {
		return true
	}
	return slicesContainsYamlAlias(node.Content)
}

func slicesContainsYamlAlias(nodes []*yaml.Node) bool {
	for _, child := range nodes {
		if hasYamlAlias(child) {
			return true
		}
	}
	return false
}

func publishReport(staged, dest string, raw []byte) (bool, error) {
	// Hard-linking a staged file in the same directory atomically publishes it
	// without overwriting an existing report or leaving lock artifacts behind.
	err := os.Link(staged, dest)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EXDEV) &&
		!errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.ENOSYS) &&
		!errors.Is(err, errors.ErrUnsupported) {
		return false, err
	}
	// Filesystems without hard links (e.g. FAT32/exFAT/SMB) still preserve atomic O_EXCL creation.
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, writeErr := out.Write(raw)
	if closeErr := errors.Join(writeErr, out.Close()); closeErr != nil {
		os.Remove(dest)
		return false, closeErr
	}
	return true, nil
}
