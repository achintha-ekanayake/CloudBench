package k8sclient

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/loader/archive"
	chartv2 "helm.sh/helm/v4/pkg/chart/v2"
	loader "helm.sh/helm/v4/pkg/chart/v2/loader"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/kube"
	"helm.sh/helm/v4/pkg/storage/driver"

	helmchart "cloudbench/deploy/helm"
)

// ReleaseName is the Helm release deploy() installs/upgrades.
const ReleaseName = "cloudbench-benchmark"

// helmDriver is the storage backend for Helm's own release records
// ("secret" is Helm's own default -- release metadata is stored as
// Secrets in the release namespace).
const helmDriver = "secret"

// helmWaitTimeout bounds how long Helm's install/upgrade action waits for
// the chart's resources to become ready. As of Story 2.1's full four-
// service topology (control-plane, frontend, catalog, checkout, orders,
// both Postgres instances, Redis, NATS -- 6 more components than Epic 1's
// control-plane+frontend skeleton needing to schedule/pull images/bind
// PVCs), this is retuned from 3m to 6m. It must stay below
// LockLeaseDuration (lock.go, 10m) with margin, so a
// legitimately-slow-but-still-running deploy() is never mistaken for a
// crashed holder and taken over mid-operation; cmd/control-plane's own
// cliDeployTimeout (its outer context budget) must in turn stay above
// LockLeaseDuration. Keep these three in sync if any one changes.
const helmWaitTimeout = 6 * time.Minute

// releaser abstracts the Helm operations DeployWith needs. Splitting it out
// lets DeployWith's install()-prerequisites check, lock handling, and
// install-vs-upgrade branching be unit-tested against a fake/mock, per the
// spec's Design Notes, without invoking Helm's SDK or a network call.
type releaser interface {
	// exists reports whether the release is already deployed.
	exists(ctx context.Context) (bool, error)
	// install performs a first-time Helm install of the release.
	install(ctx context.Context) error
	// upgrade performs a Helm upgrade of the already-existing release.
	upgrade(ctx context.Context) error
}

// Deploy runs Lifecycle's deploy() step end-to-end against a real cluster:
// it loads the kubeconfig, builds a Helm action.Configuration, loads the
// embedded chart, and delegates the install()-prerequisites check,
// locking, and install-vs-upgrade decision to DeployWith. The returned
// bool reports which happened: true for a first-time install, false for an
// upgrade of an already-deployed release.
func Deploy(ctx context.Context, kubeconfigPath string) (installed bool, err error) {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return false, err
	}
	client, err := NewClient(cfg)
	if err != nil {
		return false, err
	}

	chrt, err := loadEmbeddedChart()
	if err != nil {
		return false, fmt.Errorf("deploy: load chart: %w", err)
	}

	actionCfg, err := newHelmConfiguration(kubeconfigPath)
	if err != nil {
		return false, fmt.Errorf("deploy: configure helm: %w", err)
	}

	rel := &helmRelease{cfg: actionCfg, chrt: chrt, values: map[string]any{}}
	holder := fmt.Sprintf("control-plane-deploy-%d-%d", os.Getpid(), time.Now().UnixNano())

	return DeployWith(ctx, client, rel, holder)
}

// DeployWith implements deploy()'s decision logic: verify install()'s
// prerequisites exist (AD-13's 400 if not), acquire the lifecycle lock
// (AD-13's 409 if already held), then install or upgrade depending on
// whether the release already exists, always releasing the lock
// afterwards. Split out from Deploy as a testable seam (mirrors Story
// 1.1's install/installWith split): it takes the Helm-facing operations as
// an interface, so this function can be exercised with fakes/mocks alone.
// The returned bool reports whether this call installed (true) or
// upgraded (false) the release, so callers can report the right outcome.
func DeployWith(ctx context.Context, client kubernetes.Interface, rel releaser, holderIdentity string) (installed bool, err error) {
	if err := checkPrerequisites(ctx, client); err != nil {
		return false, err
	}

	releaseLock, lockErr := AcquireLock(ctx, client, holderIdentity, OperationDeploy)
	if lockErr != nil {
		return false, lockErr
	}
	defer func() {
		// A fresh, short-timeout context: ctx may already be at or past
		// its own deadline here (e.g. deploy() hit its outer timeout),
		// and reusing it would make the release call fail immediately in
		// exactly that case. A release failure is logged either way, not
		// silently dropped, even when the primary operation already
		// failed and err is left as that earlier error.
		releaseCtx, cancel := context.WithTimeout(context.Background(), LockReleaseTimeout)
		defer cancel()
		if relErr := releaseLock(releaseCtx); relErr != nil {
			log.Printf("k8sclient: deploy: failed to release lifecycle lock: %v", relErr)
			if err == nil {
				err = relErr
			}
		}
	}()

	exists, existsErr := rel.exists(ctx)
	if existsErr != nil {
		return false, fmt.Errorf("deploy: check existing release: %w", existsErr)
	}

	if exists {
		if upErr := rel.upgrade(ctx); upErr != nil {
			return false, fmt.Errorf("deploy: upgrade release %q: %w", ReleaseName, upErr)
		}
		return false, nil
	}

	if instErr := rel.install(ctx); instErr != nil {
		return false, fmt.Errorf("deploy: install release %q: %w", ReleaseName, instErr)
	}
	return true, nil
}

// checkPrerequisites verifies install()'s namespace, placeholder Secret,
// and placeholder PVC all exist, per AD-10's deploy()-prerequisites
// ordering decision. Any one missing returns AD-13's 400 envelope naming
// install() as the fix, rather than attempting a partial Helm apply.
func checkPrerequisites(ctx context.Context, client kubernetes.Interface) error {
	if _, err := client.CoreV1().Namespaces().Get(ctx, Namespace, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return NewPrerequisitesMissingError(fmt.Sprintf("namespace %q not found", Namespace))
		}
		return fmt.Errorf("check prerequisites: get namespace %q: %w", Namespace, err)
	}
	if _, err := client.CoreV1().Secrets(Namespace).Get(ctx, PlaceholderName, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return NewPrerequisitesMissingError(fmt.Sprintf("secret %q not found", PlaceholderName))
		}
		return fmt.Errorf("check prerequisites: get secret %q: %w", PlaceholderName, err)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(Namespace).Get(ctx, PlaceholderName, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return NewPrerequisitesMissingError(fmt.Sprintf("pvc %q not found", PlaceholderName))
		}
		return fmt.Errorf("check prerequisites: get pvc %q: %w", PlaceholderName, err)
	}
	return nil
}

// helmRelease is releaser's real, Helm-SDK-backed implementation.
type helmRelease struct {
	cfg    *action.Configuration
	chrt   *chartv2.Chart
	values map[string]any
}

func (h *helmRelease) exists(ctx context.Context) (bool, error) {
	hist := action.NewHistory(h.cfg)
	hist.Max = 1
	_, err := hist.Run(ReleaseName)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (h *helmRelease) install(ctx context.Context) error {
	inst := newInstallAction(h.cfg)
	_, err := inst.RunWithContext(ctx, h.chrt, h.values)
	return err
}

func (h *helmRelease) upgrade(ctx context.Context) error {
	up := newUpgradeAction(h.cfg)
	_, err := up.RunWithContext(ctx, ReleaseName, h.chrt, h.values)
	return err
}

// newInstallAction builds the action.Install used by helmRelease.install.
// Split out as its own function so its field settings (Namespace,
// CreateNamespace, RollbackOnFailure, ...) can be asserted directly in a
// unit test without needing to run a full install.
func newInstallAction(cfg *action.Configuration) *action.Install {
	inst := action.NewInstall(cfg)
	inst.ReleaseName = ReleaseName
	inst.Namespace = Namespace
	// install() (Story 1.1) already created the namespace; deploy() must
	// not create it a second time via Helm.
	inst.CreateNamespace = false
	// Helm v4's equivalent of `--atomic`: roll back (uninstall) on failure
	// instead of leaving a half-applied release behind.
	inst.RollbackOnFailure = true
	inst.WaitStrategy = kube.StatusWatcherStrategy
	inst.Timeout = helmWaitTimeout
	return inst
}

// newUpgradeAction builds the action.Upgrade used by helmRelease.upgrade.
// See newInstallAction's doc comment for why this is split out.
func newUpgradeAction(cfg *action.Configuration) *action.Upgrade {
	up := action.NewUpgrade(cfg)
	up.Namespace = Namespace
	// Helm v4's equivalent of `--atomic`: roll back to the last successful
	// release on failure instead of leaving a partial upgrade applied.
	up.RollbackOnFailure = true
	up.WaitStrategy = kube.StatusWatcherStrategy
	up.Timeout = helmWaitTimeout
	return up
}

// newHelmConfiguration builds a Helm action.Configuration talking to the
// same cluster/kubeconfig as the rest of the control-plane, following the
// same kubeconfig loading rules as LoadConfig (KUBECONFIG env, falling
// back to ~/.kube/config, optionally overridden by an explicit path).
func newHelmConfiguration(kubeconfigPath string) (*action.Configuration, error) {
	settings := cli.New()
	if kubeconfigPath != "" {
		settings.KubeConfig = kubeconfigPath
	}
	settings.SetNamespace(Namespace)

	actionCfg := action.NewConfiguration()
	if err := actionCfg.Init(settings.RESTClientGetter(), Namespace, helmDriver); err != nil {
		return nil, fmt.Errorf("init helm configuration: %w", err)
	}
	return actionCfg, nil
}

// loadEmbeddedChart converts the chart files embedded in helmchart.ChartFS
// into a Helm chart.Chart, per the spec's decision to embed the chart into
// the control-plane binary rather than resolve it relative to the CLI's
// working directory.
func loadEmbeddedChart() (*chartv2.Chart, error) {
	root := helmchart.ChartDir
	var files []*archive.BufferedFile

	err := fs.WalkDir(helmchart.ChartFS, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, readErr := helmchart.ChartFS.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read embedded chart file %q: %w", path, readErr)
		}
		name := strings.TrimPrefix(path, root+"/")
		files = append(files, &archive.BufferedFile{Name: name, Data: data})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk embedded chart: %w", err)
	}

	return loader.LoadFiles(files)
}
