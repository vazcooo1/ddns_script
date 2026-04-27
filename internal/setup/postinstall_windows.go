//go:build windows

package setup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/vazcooo1/ddns_script/internal/config"
)

func printPostInstall() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	data := config.DataDir()

	fmt.Println()
	fmt.Println("Next steps — install as a Windows service via NSSM (run in an ELEVATED shell):")
	fmt.Println()
	fmt.Printf(`  nssm install DDNSService "%s" run`+"\n", exe)
	fmt.Printf(`  nssm set DDNSService AppDirectory "%s"`+"\n", dir)
	fmt.Printf(`  nssm set DDNSService AppStdout    "%s\logs\stdout.log"`+"\n", data)
	fmt.Printf(`  nssm set DDNSService AppStderr    "%s\logs\stderr.log"`+"\n", data)
	fmt.Println(`  nssm set DDNSService Start         SERVICE_AUTO_START`)
	fmt.Println(`  nssm set DDNSService AppExit       Default Restart`)
	fmt.Println(`  nssm set DDNSService AppRestartDelay 5000`)
	fmt.Println(`  nssm start DDNSService`)
	fmt.Println()
	fmt.Println(`Or run (elevated shell, from the install root): .\scripts\install-service.ps1`)
}
