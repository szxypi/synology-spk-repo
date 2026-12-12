package executor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseComposeServicesLightweight(t *testing.T) {
	dir := t.TempDir()
	fpath := filepath.Join(dir, "docker-compose.yml")
	content := `
services:
  subconverter-extended:
    container_name: SubConverter-Extended
    image: ghcr.io/aethersailor/subconverter-extended:latest # inline comment
    restart: unless-stopped
  db:
    image: 'postgres:14'
    container_name: "my-db"
networks:
  default:
`
	if err := os.WriteFile(fpath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	svcs := parseComposeServicesLightweight(fpath)
	if len(svcs) != 2 {
		t.Fatalf("got %d services, want 2: %+v", len(svcs), svcs)
	}
	if svcs[0].ServiceName != "subconverter-extended" || svcs[0].ContainerName != "SubConverter-Extended" || svcs[0].Image != "ghcr.io/aethersailor/subconverter-extended:latest" {
		t.Fatalf("unexpected svc[0]: %+v", svcs[0])
	}
	if svcs[1].ServiceName != "db" || svcs[1].ContainerName != "my-db" || svcs[1].Image != "postgres:14" {
		t.Fatalf("unexpected svc[1]: %+v", svcs[1])
	}
}

func TestParseSynoSuccess(t *testing.T) {
	synologyFormatted := []byte(`{
   "data" : {
      "name" : "subs-check"
   },
   "httpd_restart" : false,
   "success" : true
}`)
	if !parseSynoSuccess(synologyFormatted) {
		t.Fatalf("expected parseSynoSuccess=true for Synology spaced JSON")
	}
	if parseSynoSuccess([]byte(`{"success" : false}`)) {
		t.Fatalf("expected parseSynoSuccess=false")
	}
}
