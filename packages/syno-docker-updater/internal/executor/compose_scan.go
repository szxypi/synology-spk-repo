package executor

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

var composeFileNames = []string{
	"docker-compose.yml",
	"docker-compose.yaml",
	"compose.yml",
	"compose.yaml",
}

type diskComposeProject struct {
	Name        string
	WorkingDir  string
	ConfigFile  string
	Services    []DiskServiceInfo
}

// scanComposeDirs scans immediate subdirectories of each root dir for docker-compose files.
func scanComposeDirs(roots []string) []diskComposeProject {
	var projects []diskComposeProject
	seenDirs := map[string]bool{}
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || strings.HasPrefix(ent.Name(), "@") {
				continue
			}
			dir := filepath.Join(root, ent.Name())
			if seenDirs[dir] {
				continue
			}
			for _, fname := range composeFileNames {
				fpath := filepath.Join(dir, fname)
				st, err := os.Stat(fpath)
				if err == nil && !st.IsDir() {
					seenDirs[dir] = true
					projName := normalizeComposeProjectName(ent.Name())
					svcs := parseComposeServicesLightweight(fpath)
					projects = append(projects, diskComposeProject{
						Name:       projName,
						WorkingDir: dir,
						ConfigFile: fpath,
						Services:   svcs,
					})
					break
				}
			}
		}
	}
	return projects
}

func normalizeComposeProjectName(dirName string) string {
	s := strings.ToLower(strings.TrimSpace(dirName))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	res := strings.TrimLeft(b.String(), "-_")
	if res == "" {
		return s
	}
	return res
}

// parseComposeServicesLightweight extracts service names, container_name, and image
// from a standard docker-compose.yml without needing a full YAML library.
func parseComposeServicesLightweight(filePath string) []DiskServiceInfo {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var services []DiskServiceInfo
	inServices := false
	servicesIndent := -1
	serviceItemIndent := -1
	var cur *DiskServiceInfo

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		raw := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))

		if !inServices {
			if trimmed == "services:" {
				inServices = true
				servicesIndent = indent
				serviceItemIndent = -1
			}
			continue
		}

		// Left the services block
		if indent <= servicesIndent {
			break
		}

		if serviceItemIndent == -1 {
			serviceItemIndent = indent
		}

		if indent == serviceItemIndent && strings.HasSuffix(trimmed, ":") && !strings.HasPrefix(trimmed, "-") {
			if cur != nil {
				services = append(services, *cur)
			}
			name := strings.TrimSuffix(trimmed, ":")
			name = strings.Trim(name, `"' `)
			cur = &DiskServiceInfo{ServiceName: name}
			continue
		}

		if cur != nil && indent > serviceItemIndent {
			if strings.HasPrefix(trimmed, "image:") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "image:"))
				val = stripInlineComment(val)
				cur.Image = strings.Trim(val, `"' `)
			} else if strings.HasPrefix(trimmed, "container_name:") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "container_name:"))
				val = stripInlineComment(val)
				cur.ContainerName = strings.Trim(val, `"' `)
			}
		}
	}
	if cur != nil {
		services = append(services, *cur)
	}
	return services
}

func stripInlineComment(s string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
				return strings.TrimSpace(s[:i])
			}
		}
	}
	return strings.TrimSpace(s)
}
