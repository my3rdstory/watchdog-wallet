// watchdog-wallet은 와치독 월렛의 실행 파일이다.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"watchdog-wallet/internal/config"
	"watchdog-wallet/internal/store"
	appweb "watchdog-wallet/internal/web"
)

// version은 배포 빌드가 -ldflags "-X main.version=..."로 바꾼다.
var version = "dev"

const lockFileName = "watchdog.lock"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve(stderr)
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	default:
		fmt.Fprintf(stderr, "알 수 없는 하위 명령이다: %s\n쓸 수 있는 명령: serve, version\n", cmd)
		return 2
	}
}

// errLocked는 같은 데이터 폴더를 다른 프로세스가 쓰고 있다는 뜻이다.
var errLocked = errors.New("같은 데이터 폴더로 다른 프로세스가 돌고 있다")

// acquireLock은 데이터 폴더의 watchdog.lock에 배타 flock을 건다.
// 돌려준 파일은 프로세스가 끝날 때까지 열어 둔다.
func acquireLock(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFileName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errLocked
		}
		return nil, err
	}
	return f, nil
}

func serve(stderr io.Writer) int {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := cfg.PrepareDataDir(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	level := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	lock, err := acquireLock(cfg.DataDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer lock.Close()

	st, err := store.Open(filepath.Join(cfg.DataDir, store.DBFileName), cfg.Network)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// 세션 정리 고루틴은 DB를 닫기 전에 멈춘다.
	cleanupCtx, stopCleanup := context.WithCancel(ctx)
	var cleanupWG sync.WaitGroup
	var closeOnce sync.Once
	closeStore := func() {
		closeOnce.Do(func() {
			stopCleanup()
			cleanupWG.Wait()
			if err := st.Close(); err != nil {
				log.Error("DB를 닫지 못했다", "error", err)
			}
		})
	}
	defer closeStore() // 잠금(lock.Close)보다 먼저 실행된다

	handler, err := appweb.New(appweb.Options{
		Network:          cfg.Network,
		CookieSecure:     cfg.CookieSecure,
		TrustedOrigins:   cfg.TrustedOrigins,
		ScanBatchBlocks:  cfg.ScanBatchBlocks,
		ScanBatchPauseMs: cfg.ScanBatchPauseMs,
		SyncIntervalSec:  int(cfg.SyncInterval / time.Second),
		DB:               st.DB(),
		SchemaVersion:    st.SchemaVersion(),
		AppVersion:       version,
		Log:              log,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cleanupWG.Add(1)
	go func() {
		defer cleanupWG.Done()
		appweb.SessionCleanup(cleanupCtx, st.DB(), log)
	}()
	ln, err := net.Listen("tcp4", cfg.ListenAddr())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ctx.Err() != nil {
		ln.Close()
		log.Info("시작하기 전에 종료 신호를 받았다")
		return 0
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	log.Info("시작한다", "network", cfg.Network, "listen", ln.Addr().String(), "data_dir", cfg.DataDir, "version", version)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(stderr, err)
			return 1
		}
	case <-ctx.Done():
		log.Info("종료 신호를 받았다")
		// 신호를 받은 때부터 30초 하나 안에서 서버 정리와 DB 닫기를 끝낸다.
		deadline := time.Now().Add(30 * time.Second)
		sctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			log.Error("서버를 제때 정리하지 못해 남은 연결을 끊는다", "error", err)
			if err := srv.Close(); err != nil {
				log.Error("서버를 닫지 못했다", "error", err)
			}
		}
		closeStore()
		log.Info("종료한다", "remaining", time.Until(deadline).Round(time.Millisecond).String())
	}
	return 0
}
