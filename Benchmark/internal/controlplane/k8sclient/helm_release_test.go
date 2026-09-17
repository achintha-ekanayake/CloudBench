package k8sclient

import (
	"context"
	"io"
	"testing"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	"helm.sh/helm/v4/pkg/kube"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	"helm.sh/helm/v4/pkg/registry"
	releasev1 "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
)

// fakeHelmConfiguration builds a Helm action.Configuration backed entirely
// by in-memory fakes: helm.sh/helm/v4/pkg/kube/fake's PrintingKubeClient
// (which never dials a real cluster -- it renders/records what it would
// have sent) and an in-memory release-storage driver. This lets
// helmRelease's exists()/install()/upgrade() methods be exercised through
// the real Helm SDK -- not a mock of it -- without a live cluster or any
// network call, mirroring the harness Helm's own action package tests use
// internally (see actionConfigFixture in helm's pkg/action/action_test.go).
func fakeHelmConfiguration(t *testing.T) *action.Configuration {
	t.Helper()

	registryClient, err := registry.NewClient()
	if err != nil {
		t.Fatalf("registry.NewClient() error = %v, want nil", err)
	}

	return &action.Configuration{
		Releases:       storage.Init(driver.NewMemory()),
		KubeClient:     &kubefake.PrintingKubeClient{Out: io.Discard},
		Capabilities:   common.DefaultCapabilities,
		RegistryClient: registryClient,
	}
}

func testHelmRelease(t *testing.T) *helmRelease {
	t.Helper()
	chrt, err := loadEmbeddedChart()
	if err != nil {
		t.Fatalf("loadEmbeddedChart() error = %v, want nil", err)
	}
	return &helmRelease{cfg: fakeHelmConfiguration(t), chrt: chrt, values: map[string]any{}}
}

func TestHelmRelease_ExistsFalseBeforeInstall(t *testing.T) {
	rel := testHelmRelease(t)

	exists, err := rel.exists(context.Background())
	if err != nil {
		t.Fatalf("exists() error = %v, want nil", err)
	}
	if exists {
		t.Fatal("exists() = true, want false before any install")
	}
}

// TestHelmRelease_InstallExistsUpgrade exercises install()/exists()/
// upgrade() back-to-back against the real Helm SDK (fake-backed, no live
// cluster) and asserts the resulting release records land in the
// "cloudbench" namespace -- i.e. that the Namespace field set on the
// action.Install/action.Upgrade objects actually took effect end-to-end,
// not just that the field was assigned.
func TestHelmRelease_InstallExistsUpgrade(t *testing.T) {
	rel := testHelmRelease(t)

	if err := rel.install(context.Background()); err != nil {
		t.Fatalf("install() error = %v, want nil", err)
	}

	exists, err := rel.exists(context.Background())
	if err != nil {
		t.Fatalf("exists() after install error = %v, want nil", err)
	}
	if !exists {
		t.Fatal("exists() after install = false, want true")
	}

	if err := rel.upgrade(context.Background()); err != nil {
		t.Fatalf("upgrade() error = %v, want nil", err)
	}

	releases, err := rel.cfg.Releases.History(ReleaseName)
	if err != nil {
		t.Fatalf("Releases.History() error = %v, want nil", err)
	}
	if len(releases) != 2 {
		t.Fatalf("release history length = %d, want 2 (one install, one upgrade)", len(releases))
	}
	for _, r := range releases {
		rv, ok := r.(*releasev1.Release)
		if !ok {
			t.Fatalf("release entry type = %T, want *releasev1.Release", r)
		}
		if rv.Namespace != Namespace {
			t.Errorf("release %q revision %d namespace = %q, want %q", rv.Name, rv.Version, rv.Namespace, Namespace)
		}
	}

	if err := rel.uninstall(context.Background()); err != nil {
		t.Fatalf("uninstall() error = %v, want nil", err)
	}

	exists, err = rel.exists(context.Background())
	if err != nil {
		t.Fatalf("exists() after uninstall error = %v, want nil", err)
	}
	if exists {
		t.Fatal("exists() after uninstall = true, want false")
	}
}

// -- newInstallAction / newUpgradeAction field assertions --
//
// These check the exact fields the coordinator's review called out
// (Namespace, CreateNamespace, RollbackOnFailure) directly on the
// constructed action.Install/action.Upgrade, independent of the
// behavioral round-trip above -- a pure, fast check with no chart
// rendering or storage involved.

func TestNewInstallAction_SetsExpectedFields(t *testing.T) {
	inst := newInstallAction(action.NewConfiguration())

	if inst.ReleaseName != ReleaseName {
		t.Errorf("ReleaseName = %q, want %q", inst.ReleaseName, ReleaseName)
	}
	if inst.Namespace != Namespace {
		t.Errorf("Namespace = %q, want %q", inst.Namespace, Namespace)
	}
	if inst.CreateNamespace {
		t.Error("CreateNamespace = true, want false (install() already created it)")
	}
	if !inst.RollbackOnFailure {
		t.Error("RollbackOnFailure = false, want true (Helm v4's --atomic equivalent)")
	}
	if inst.WaitStrategy != kube.StatusWatcherStrategy {
		t.Errorf("WaitStrategy = %q, want %q (required for RollbackOnFailure to actually detect a failure)", inst.WaitStrategy, kube.StatusWatcherStrategy)
	}
	if inst.Timeout != helmWaitTimeout {
		t.Errorf("Timeout = %v, want %v", inst.Timeout, helmWaitTimeout)
	}
}

func TestNewUpgradeAction_SetsExpectedFields(t *testing.T) {
	up := newUpgradeAction(action.NewConfiguration())

	if up.Namespace != Namespace {
		t.Errorf("Namespace = %q, want %q", up.Namespace, Namespace)
	}
	if !up.RollbackOnFailure {
		t.Error("RollbackOnFailure = false, want true (Helm v4's --atomic equivalent)")
	}
	if up.WaitStrategy != kube.StatusWatcherStrategy {
		t.Errorf("WaitStrategy = %q, want %q (required for RollbackOnFailure to actually detect a failure)", up.WaitStrategy, kube.StatusWatcherStrategy)
	}
	if up.Timeout != helmWaitTimeout {
		t.Errorf("Timeout = %v, want %v", up.Timeout, helmWaitTimeout)
	}
}

// TestNewUninstallAction_SetsExpectedFields guards against the review
// finding this exact gap: Uninstall.Run's first step calls
// GetWaiterWithOptions(u.WaitStrategy, ...), and the zero-value strategy
// ("") makes Helm's kube.Client return "wait strategy not set" immediately
// -- WaitStrategy must be set, just like newInstallAction/newUpgradeAction
// already do.
func TestNewUninstallAction_SetsExpectedFields(t *testing.T) {
	un := newUninstallAction(action.NewConfiguration())

	if un.WaitStrategy != kube.StatusWatcherStrategy {
		t.Errorf("WaitStrategy = %q, want %q (required or Uninstall.Run fails immediately with \"wait strategy not set\")", un.WaitStrategy, kube.StatusWatcherStrategy)
	}
	if un.Timeout != helmWaitTimeout {
		t.Errorf("Timeout = %v, want %v", un.Timeout, helmWaitTimeout)
	}
}
