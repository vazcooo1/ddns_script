//go:build linux

package setup

import "fmt"

func printPostInstall() {
	fmt.Println()
	fmt.Println("Next steps:")
	fmt.Println("  sudo systemctl enable --now ddns-service")
	fmt.Println("  sudo systemctl status ddns-service")
	fmt.Println("  sudo journalctl -u ddns-service -f")
	fmt.Println()
}
