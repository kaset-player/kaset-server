// Package roomcmd builds the shared room server command.
package roomcmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/kaset-player/kaset-protocol"
	"github.com/kaset-player/kaset-server/room"
)

// Serve builds the room server command for both executables.
func Serve(name string) *cobra.Command {
	var options room.Options
	serve := &cobra.Command{
		Use: name + " [video-kimliği|url]", Short: "Davetli dinleme odası sunucusunu başlat",
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			video := ""
			if len(args) > 0 {
				video = args[0]
			}
			if video != "" {
				id, err := protocol.VideoID(video)
				if err != nil {
					return err
				}
				video = id
			}
			return room.Serve(cmd.Context(), video, options, func(base, guest, owner string) error {
				if guest == "" {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "Sunucu:", base)
					return err
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "Davet: %s\nOda sahibi: %s\nOda duraklatılmış olarak açıldı.\n", guest, owner)
				return err
			})
		},
	}
	serve.Flags().StringVar(&options.Listen, "listen", "127.0.0.1:8090", "Dinleme adresi")
	serve.Flags().StringVar(&options.PublicURL, "public-url", "http://127.0.0.1:8090", "Davet bağlantısının genel adresi")
	serve.Flags().StringVar(&options.CertFile, "tls-cert", "", "TLS sertifika dosyası")
	serve.Flags().StringVar(&options.KeyFile, "tls-key", "", "TLS anahtarı dosyası")
	serve.Flags().StringVar(&options.CreationKeyFile, "create-key-file", "", "Oda oluşturmayı anahtarla sınırla (isteğe bağlı)")
	serve.Flags().BoolVar(&options.TrustLocalProxy, "trust-local-proxy", false, "Yerel ters vekilin eklediği X-Kaset-Peer başlığına güven")
	return serve
}
