// watchdog-wallet은 와치독 월렛의 실행 파일이다.
package main

import (
	"context"
	"database/sql"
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
	"watchdog-wallet/internal/notify"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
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
	case "reset-secrets":
		return resetSecrets(stdout, stderr)
	case "backup":
		return backup(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	default:
		fmt.Fprintf(stderr, "알 수 없는 하위 명령이다: %s\n쓸 수 있는 명령: serve, backup, reset-secrets, version\n", cmd)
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
	has, err := store.HasEncryptedSecrets(ctx, st.DB())
	if err != nil {
		st.Close()
		fmt.Fprintln(stderr, err)
		return 1
	}
	box, err := secret.LoadOrCreate(cfg.DataDir, has)
	if err != nil {
		st.Close()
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

	// 6.5.12절: 일꾼을 띄우기 전에 끝나지 않은 실행 행을 interrupted로 고친다. 실패하면 시작하지 않는다.
	if err := recoverRuns(ctx, st.DB(), log); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	worker := syncer.New(syncer.Options{
		DB:           st.DB(),
		Log:          log,
		Chain:        cfg.NetworkInfo.CoreChain,
		BatchBlocks:  cfg.ScanBatchBlocks,
		BatchPause:   time.Duration(cfg.ScanBatchPauseMs) * time.Millisecond,
		Node:         appweb.SyncNodeFactory(st.DB(), box),
		SyncInterval: cfg.SyncInterval,
	})
	worker.Start(ctx)
	var stopWorker sync.Once
	stopSync := func() { stopWorker.Do(worker.Stop) }
	syncAbandoned := false // 30초 안에 멈추지 않아 기다림을 포기했으면 true. 이때 defer가 다시 기다리지 않는다
	defer func() {         // DB를 닫기(closeStore) 전에 실행된다
		if !syncAbandoned {
			stopSync()
		}
	}()

	// 6.10절: 알림 시계는 신호 ctx에서 멈추고, 종료 때 HTTP 서버를 정리한 뒤 DB를 닫기 전에 기다린다.
	notifier := notify.New(notify.Options{DB: st.DB(), Box: box, APIBase: cfg.TelegramAPIBase,
		RetryDelays: cfg.NotifyRetryDelays, Logger: log})
	notifyCtx, cancelNotify := context.WithCancel(ctx)
	notifier.Start(notifyCtx)
	var waitNotifier sync.Once
	stopNotify := func() { waitNotifier.Do(func() { cancelNotify(); notifier.Wait() }) }
	notifyAbandoned := false // 30초 안에 멈추지 않아 기다림을 포기했으면 true
	defer func() {           // DB를 닫기(closeStore) 전에 실행된다
		if !notifyAbandoned {
			stopNotify()
		}
	}()

	// 6.5.12절: 모든 계정을 ID 순서로 요청한다(trigger startup). HTTP 리스너를 열기 전에 끝낸다.
	if _, err := requestStartup(ctx, st.DB(), worker, log); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	handler, err := appweb.New(appweb.Options{
		Network:          cfg.Network,
		CookieSecure:     cfg.CookieSecure,
		TrustedOrigins:   cfg.TrustedOrigins,
		Port:             cfg.Port,
		ScanBatchBlocks:  cfg.ScanBatchBlocks,
		ScanBatchPauseMs: cfg.ScanBatchPauseMs,
		SyncIntervalSec:  int(cfg.SyncInterval / time.Second),
		DB:               st.DB(),
		SchemaVersion:    st.SchemaVersion(),
		AppVersion:       version,
		Log:              log,
		Secrets:          box,
		Notifier:         notifier,
		Sync:             worker,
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
		// 돌던 동기화의 취소는 신호 ctx에서 이미 시작됐다(일꾼 ctx가 거기서 나온다). 서버 정리와 나란히 일꾼이 끝나기를 기다린다.
		syncStopped := make(chan struct{})
		go func() {
			stopSync()
			close(syncStopped)
		}()
		notifyStopped := make(chan struct{})
		go func() {
			stopNotify()
			close(notifyStopped)
		}()
		sctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			log.Error("서버를 제때 정리하지 못해 남은 연결을 끊는다", "error", err)
			if err := srv.Close(); err != nil {
				log.Error("서버를 닫지 못했다", "error", err)
			}
		}
		select {
		case <-syncStopped:
		case <-time.After(time.Until(deadline)):
			log.Warn("동기화가 30초 안에 멈추지 않아 DB를 닫고 끝낸다")
			syncAbandoned = true
		}
		select {
		case <-notifyStopped:
		default:
			select {
			case <-notifyStopped:
			case <-time.After(time.Until(deadline)):
				log.Warn("알림이 30초 안에 멈추지 않아 DB를 닫고 끝낸다")
				notifyAbandoned = true
			}
		}
		closeStore()
		log.Info("종료한다", "remaining", time.Until(deadline).Round(time.Millisecond).String())
	}
	return 0
}

// recoverRuns는 끝나지 않은 실행 행을 interrupted로 고친다(PRD 6.5.12절). 고친 행 수만 로그에 남긴다.
func recoverRuns(ctx context.Context, db *sql.DB, log *slog.Logger) error {
	n, err := store.InterruptOpenRuns(ctx, db)
	if err != nil {
		return err
	}
	log.Info("끝나지 않은 동기화 실행을 고쳤다", "interrupted", n)
	return nil
}

// syncRequester는 동기화 요청을 받는 쪽이다. *syncer.Worker가 그렇다.
type syncRequester interface {
	Request(accountID int64, trigger string) syncer.RequestResult
}

// requestStartup은 지우는 중이 아닌 모든 계정을 ID 오름차순으로 trigger startup으로 요청한다(PRD 6.5.12절).
// 요청한 계정 수만 로그에 남긴다. 계정 목록을 읽지 못하면 오류를 돌려주고, serve는 시작하지 않는다.
func requestStartup(ctx context.Context, db *sql.DB, w syncRequester, log *slog.Logger) (int, error) {
	list, err := store.ListAccounts(ctx, db) // deleting = 0만, id 오름차순
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range list {
		if w.Request(a.ID, "startup") != syncer.Rejected {
			n++
		}
	}
	log.Info("시작할 때 동기화를 요청했다", "accounts", n)
	return n, nil
}

// resetSecrets는 reset-secrets 하위 명령이다(PRD 6.12.1절).
func resetSecrets(stdout, stderr io.Writer) int {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := os.Stat(cfg.DataDir); err != nil {
		fmt.Fprintf(stderr, "데이터 폴더를 열지 못했다. reset-secrets는 폴더를 만들지 않는다: %v\n", err)
		return 1
	}
	if err := cfg.PrepareDataDir(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	lock, err := acquireLock(cfg.DataDir)
	if err != nil {
		if errors.Is(err, errLocked) {
			fmt.Fprintf(stderr, "%v. 서버가 돌고 있으면 먼저 멈춘다\n", err)
		} else {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}
	defer lock.Close()

	dbPath := filepath.Join(cfg.DataDir, store.DBFileName)
	if _, err := os.Stat(dbPath); err == nil {
		st, err := store.Open(dbPath, cfg.Network)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		err = store.ResetSecrets(context.Background(), st.DB())
		if cerr := st.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "저장한 RPC 비밀번호와 텔레그램 토큰을 지우고 알림을 껐다")
	} else if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stdout, "watchdog.db가 없어 DB 단계는 건너뛴다")
	} else {
		fmt.Fprintln(stderr, err)
		return 1
	}

	keyPath := filepath.Join(cfg.DataDir, secret.KeyFileName)
	if _, err := os.Lstat(keyPath); err == nil {
		old := keyPath + ".old-" + time.Now().UTC().Format("20060102T150405Z")
		// 덮어쓰지 않도록 하드 링크로 이름을 붙인 뒤 원래 이름을 지운다.
		if err := os.Link(keyPath, old); err != nil {
			fmt.Fprintf(stderr, "기존 secret.key의 이름을 바꾸지 못했다: %v\n", err)
			return 1
		}
		if err := os.Remove(keyPath); err != nil {
			fmt.Fprintf(stderr, "기존 secret.key를 치우지 못했다: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "기존 secret.key를 %s 로 옮겼다\n", filepath.Base(old))
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := secret.Create(cfg.DataDir); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, "새 secret.key를 만들었다")
	return 0
}
