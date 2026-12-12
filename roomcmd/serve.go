// Package roomcmd builds the shared room server command.
package roomcmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/kaset-player/kaset-protocol"
	"github.com/kaset-player/kaset-server/internal/update"
	"github.com/kaset-player/kaset-server/internal/version"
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
	serve.Flags().StringVar(&options.ControlSocket, "control-socket", "", "Yerel yönetim bildirim soketi (Unix, 0600)")
	serve.Flags().BoolVar(&options.TrustLocalProxy, "trust-local-proxy", false, "Yerel ters vekilin eklediği X-Kaset-Peer başlığına güven")
	serve.Flags().BoolVar(&options.RejectOldClients, "reject-old-clients", false, "Kritik sürüm eşiğinin altındaki eski istemcilerin katılımını reddet")
	serve.AddCommand(newVersionCommand(), newNotifyCommand())
	return serve
}

func newVersionCommand() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Sürüm bilgisini göster veya güncelleme denetle",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !check {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "kaset-server version %s\n", version.Number)
				return err
			}
			manifest, err := update.Fetch(cmd.Context(), "", nil, false)
			if err != nil {
				return err
			}
			if cmp, err := protocol.CompareVersion(manifest.Version, version.Number); err == nil && cmp > 0 {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Yeni kaset-server sürümü mevcut: %s (kurulu: %s)\nİndirme: https://github.com/kaset-player/kaset-server/releases/latest\n", manifest.Version, version.Number)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "kaset-server güncel (%s).\n", version.Number)
			return err
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Yeni sunucu sürümünü kontrol et")
	return cmd
}

func newNotifyCommand() *cobra.Command {
	var roomName, socketPath string
	cmd := &cobra.Command{
		Use:   "notify <mesaj>",
		Short: "Aktif odalara Sunucu bildirimi gönder",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			count, err := room.SendNotify(cmd.Context(), socketPath, roomName, args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%d odaya bildirim gönderildi.\n", count)
			return err
		},
	}
	cmd.Flags().StringVar(&roomName, "room", "", "Yalnızca belirli bir odaya gönder")
	cmd.Flags().StringVar(&socketPath, "control-socket", "", "Çalışan kaset-server kontrol soketi yolu")
	return cmd
}
