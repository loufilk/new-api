package model

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func groupSnapshotAdmission(t *testing.T) *gin.Context {
	t.Helper()
	setupGroupRenameTest(t)
	guard, err := BeginGroupConfigRead(t.Context())
	require.NoError(t, err)
	require.NoError(t, guard.Finish())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set(GroupConfigVersionContextKey, guard.Version)
	return c
}

func TestGroupConfigSnapshotPostgres(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	t.Run("one_final_primary_read_preserves_existing_fences", func(t *testing.T) {
		c := groupSnapshotAdmission(t)
		queries := 0
		const hook = "count_group_snapshot_primary_reads"
		require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "options" {
				queries++
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
		guard, err := BeginRequestGroupConfigSnapshot(c)
		require.NoError(t, err)
		defer guard.Close()
		require.Zero(t, queries, "read-only calculation has not consulted primary yet")
		require.NoError(t, guard.Finish())
		require.Equal(t, 1, queries)
		guard, err = BeginRequestGroupConfigRead(c)
		require.NoError(t, err)
		defer guard.Close()
		require.Equal(t, 2, queries, "the existing opening fence remains a primary read")
		require.NoError(t, guard.Finish())
		require.Equal(t, 3, queries)
		require.NoError(t, CheckRequestGroupConfigVersion(c))
		require.Equal(t, 4, queries, "pre-consume retains its own primary fence")
		guard, err = BeginGroupConfigRead(t.Context())
		require.NoError(t, err)
		defer guard.Close()
		require.Equal(t, 5, queries, "authentication still opens against primary")
		require.NoError(t, guard.Finish())
		require.Equal(t, 6, queries)
	})
	t.Run("local_identity_and_initialization_fail_closed", func(t *testing.T) {
		c := groupSnapshotAdmission(t)
		for _, value := range []any{"0", int64(1)} {
			c.Set(GroupConfigVersionContextKey, value)
			guard, err := BeginRequestGroupConfigSnapshot(c)
			require.ErrorIs(t, err, ErrGroupConfigChanged)
			require.Nil(t, guard)
		}
		c.Set(GroupConfigVersionContextKey, int64(0))
		request := c.Request
		c.Request = nil
		guard, err := BeginRequestGroupConfigSnapshot(c)
		require.ErrorIs(t, err, ErrGroupConfigChanged)
		require.Nil(t, guard)
		c.Request = request
		groupConfigRuntimeInvalid.Store(true)
		guard, err = BeginRequestGroupConfigSnapshot(c)
		require.ErrorIs(t, err, ErrGroupConfigChanged)
		require.Nil(t, guard)
		groupConfigRuntimeInvalid.Store(false)
		groupConfigVersionInitialized.Store(false)
		guard, err = BeginRequestGroupConfigSnapshot(c)
		require.ErrorIs(t, err, ErrGroupConfigChanged)
		require.Nil(t, guard)
		require.True(t, groupConfigRuntimeMutex.TryLock())
		groupConfigRuntimeMutex.Unlock()
	})
	t.Run("internal_calls_without_admission_remain_noops", func(t *testing.T) {
		c := groupSnapshotAdmission(t)
		delete(c.Keys, GroupConfigVersionContextKey)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		c.Request = c.Request.WithContext(ctx)
		for _, candidate := range []*gin.Context{nil, c} {
			guard, err := BeginRequestGroupConfigSnapshot(candidate)
			require.NoError(t, err)
			require.False(t, guard.locked)
			require.NoError(t, guard.Finish())
		}
	})
	t.Run("canceled_begin_and_finish_release_local_lock", func(t *testing.T) {
		c := groupSnapshotAdmission(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		guard, err := BeginRequestGroupConfigSnapshot(c)
		require.NoError(t, err)
		defer guard.Close()
		writerEntered := groupConfigRuntimeMutex.TryLock()
		if writerEntered {
			groupConfigRuntimeMutex.Unlock()
		}
		require.False(t, writerEntered, "a local writer cannot publish a partial snapshot")
		cancel()
		require.ErrorIs(t, guard.Finish(), context.Canceled)
		require.True(t, groupConfigRuntimeMutex.TryLock())
		groupConfigRuntimeMutex.Unlock()
		guard, err = BeginRequestGroupConfigSnapshot(c)
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, guard)
		require.True(t, groupConfigRuntimeMutex.TryLock())
		groupConfigRuntimeMutex.Unlock()
	})
	t.Run("primary_failure_and_malformed_version_release_local_lock", func(t *testing.T) {
		c := groupSnapshotAdmission(t)
		guard, err := BeginRequestGroupConfigSnapshot(c)
		require.NoError(t, err)
		defer guard.Close()
		failure := errors.New("synthetic primary read failure")
		const hook = "fail_group_snapshot_primary_read"
		require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "options" {
				tx.AddError(failure)
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
		require.ErrorIs(t, guard.Finish(), failure)
		require.True(t, groupConfigRuntimeMutex.TryLock())
		groupConfigRuntimeMutex.Unlock()
		require.NoError(t, DB.Callback().Query().Remove(hook))
		guard, err = BeginRequestGroupConfigSnapshot(c)
		require.NoError(t, err)
		defer guard.Close()
		setGroupGuardOption(t, groupConfigVersionOptionKey, "invalid-version")
		require.ErrorIs(t, guard.Finish(), ErrGroupConfigChanged)
		require.True(t, groupConfigRuntimeMutex.TryLock())
		groupConfigRuntimeMutex.Unlock()
	})
}

const groupSnapshotReaderEnvironment = "NEWAPI_TEST_GROUP_SNAPSHOT_READER"

// The reader is a separate process with Redis disabled and no invalidation
// subscription. The writer uses the real option transaction on the same PG DB.
func TestGroupConfigSnapshotCrossProcessPostgres(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	if os.Getenv(groupSnapshotReaderEnvironment) == "1" {
		runGroupSnapshotReader(t)
		return
	}
	setupGroupRenameTest(t)
	var groups map[string]float64
	require.NoError(t, common.UnmarshalJsonStr(ratio_setting.GroupRatio2JSONString(), &groups))
	setRatio := func(ratio float64) {
		t.Helper()
		groups["snapshot"] = ratio
		wire, err := common.Marshal(groups)
		require.NoError(t, err)
		require.NoError(t, UpdateOption("GroupRatio", string(wire)))
	}
	setRatio(1)
	initial, err := readGroupConfigVersion(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	reader := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGroupConfigSnapshotCrossProcessPostgres$", "-test.v")
	reader.Env = append(os.Environ(), groupSnapshotReaderEnvironment+"=1")
	reader.WaitDelay = 2 * time.Second
	stdin, err := reader.StdinPipe()
	require.NoError(t, err)
	stdout, err := reader.StdoutPipe()
	require.NoError(t, err)
	reader.Stderr = os.Stderr
	require.NoError(t, reader.Start())
	defer func() {
		_ = stdin.Close()
		require.NoError(t, reader.Wait())
		require.NoError(t, ctx.Err())
	}()
	scanner := bufio.NewScanner(stdout)
	exchange := func(command, expected string) {
		t.Helper()
		if command != "" {
			_, err := fmt.Fprintln(stdin, command)
			require.NoError(t, err)
		}
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "SNAPSHOT ") {
				require.Equal(t, "SNAPSHOT "+expected, scanner.Text())
				return
			}
		}
		require.FailNow(t, "reader ended before expected boundary", "expected %s: %v", expected, scanner.Err())
	}
	exchange("", fmt.Sprintf("ready %d", initial))
	// This commit occurs before the next read-only segment opens.
	setRatio(2)
	exchange("open", "open 1")
	exchange("finish", "rejected 0")
	exchange("existing-begin", "opening-rejected")
	exchange("refresh", "refreshed 2")
	// This commit crosses an already open read-only segment on the other node.
	exchange("open", "open 2")
	setRatio(3)
	exchange("finish", "rejected 0")
	exchange("existing-begin", "opening-rejected")
	exchange("refresh", "refreshed 3")
	exchange("open", "open 3")
	exchange("finish", "accepted 1")
}

func runGroupSnapshotReader(t *testing.T) {
	t.Helper()
	admission, err := BeginGroupConfigRead(t.Context())
	require.NoError(t, err)
	require.NoError(t, admission.Finish())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set(GroupConfigVersionContextKey, admission.Version)
	fmt.Printf("SNAPSHOT ready %d\n", admission.Version)
	var guard *GroupConfigRead
	accepted := 0
	defer func() { guard.Close() }()
	for scanner := bufio.NewScanner(os.Stdin); scanner.Scan(); {
		switch scanner.Text() {
		case "open":
			require.Nil(t, guard)
			guard, err = BeginRequestGroupConfigSnapshot(c)
			require.NoError(t, err)
			fmt.Printf("SNAPSHOT open %.0f\n", ratio_setting.GetGroupRatio("snapshot"))
		case "finish":
			require.NotNil(t, guard)
			err = guard.Finish()
			guard = nil
			if err != nil {
				require.ErrorIs(t, err, ErrGroupConfigChanged)
				fmt.Printf("SNAPSHOT rejected %d\n", accepted)
			} else {
				accepted++ // No calculated result is used until primary agrees.
				fmt.Printf("SNAPSHOT accepted %d\n", accepted)
			}
		case "existing-begin":
			old, err := BeginRequestGroupConfigRead(c)
			require.ErrorIs(t, err, ErrGroupConfigChanged)
			require.Nil(t, old)
			fmt.Println("SNAPSHOT opening-rejected")
		case "refresh":
			require.Nil(t, guard)
			admission, err := BeginGroupConfigRead(t.Context())
			require.NoError(t, err)
			require.NoError(t, admission.Finish())
			c.Set(GroupConfigVersionContextKey, admission.Version)
			fmt.Printf("SNAPSHOT refreshed %.0f\n", ratio_setting.GetGroupRatio("snapshot"))
		default:
			require.FailNow(t, "unknown snapshot test command")
		}
	}
}
