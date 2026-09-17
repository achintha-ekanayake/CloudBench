package k8sclient

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// mockReleaser is a releaser (and uninstaller, teardown.go) test double: it
// records which of install()/upgrade()/uninstall() was called (and how many
// times) so DeployWith's/TeardownWith's decision logic can be asserted
// without invoking Helm's SDK.
type mockReleaser struct {
	existsResult bool
	existsErr    error
	installErr   error
	upgradeErr   error
	uninstallErr error

	existsCalls    int
	installCalls   int
	upgradeCalls   int
	uninstallCalls int
}

func (m *mockReleaser) exists(ctx context.Context) (bool, error) {
	m.existsCalls++
	return m.existsResult, m.existsErr
}

func (m *mockReleaser) install(ctx context.Context) error {
	m.installCalls++
	return m.installErr
}

func (m *mockReleaser) upgrade(ctx context.Context) error {
	m.upgradeCalls++
	return m.upgradeErr
}

func (m *mockReleaser) uninstall(ctx context.Context) error {
	m.uninstallCalls++
	return m.uninstallErr
}

func fullyInstalledClient() *fake.Clientset {
	return fake.NewSimpleClientset(existingNamespace(), existingSecret(), existingPVC())
}

// -- checkPrerequisites --

func TestCheckPrerequisites_AllPresentSucceeds(t *testing.T) {
	client := fullyInstalledClient()

	if err := checkPrerequisites(context.Background(), client); err != nil {
		t.Fatalf("checkPrerequisites() error = %v, want nil", err)
	}
}

func TestCheckPrerequisites_MissingNamespaceReturns400(t *testing.T) {
	client := fake.NewSimpleClientset(existingSecret(), existingPVC())

	err := checkPrerequisites(context.Background(), client)
	assertPrerequisitesMissing(t, err)
}

func TestCheckPrerequisites_MissingSecretReturns400(t *testing.T) {
	client := fake.NewSimpleClientset(existingNamespace(), existingPVC())

	err := checkPrerequisites(context.Background(), client)
	assertPrerequisitesMissing(t, err)
}

func TestCheckPrerequisites_MissingPVCReturns400(t *testing.T) {
	client := fake.NewSimpleClientset(existingNamespace(), existingSecret())

	err := checkPrerequisites(context.Background(), client)
	assertPrerequisitesMissing(t, err)
}

func assertPrerequisitesMissing(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("checkPrerequisites() error = nil, want AD-13's 400 envelope")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 400 {
		t.Fatalf("HTTPStatus = %d, want 400", lifecycleErr.HTTPStatus)
	}
}

// -- DeployWith --

func TestDeployWith_MissingPrerequisitesSkipsLockAndHelm(t *testing.T) {
	client := fake.NewSimpleClientset() // nothing installed
	rel := &mockReleaser{}

	_, err := DeployWith(context.Background(), client, rel, "holder-a")
	assertPrerequisitesMissing(t, err)

	if rel.installCalls != 0 || rel.upgradeCalls != 0 {
		t.Fatalf("install/upgrade calls = %d/%d, want 0/0 when prerequisites are missing", rel.installCalls, rel.upgradeCalls)
	}
	if _, lockErr := client.CoordinationV1().Leases(Namespace).Get(context.Background(), LockName, metav1.GetOptions{}); lockErr == nil {
		t.Fatal("expected no lock to have been acquired when prerequisites are missing")
	}
}

func TestDeployWith_LockHeldReturns409AndSkipsHelm(t *testing.T) {
	client := fullyInstalledClient()

	release, err := AcquireLock(context.Background(), client, "someone-else", OperationDeploy)
	if err != nil {
		t.Fatalf("failed to seed a held lock: %v", err)
	}
	defer func() { _ = release(context.Background()) }()

	rel := &mockReleaser{}
	_, err = DeployWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("DeployWith() error = nil, want AD-13's 409 conflict")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", lifecycleErr.HTTPStatus)
	}
	if rel.installCalls != 0 || rel.upgradeCalls != 0 {
		t.Fatalf("install/upgrade calls = %d/%d, want 0/0 when the lock is held", rel.installCalls, rel.upgradeCalls)
	}
}

func TestDeployWith_NewReleaseInstalls(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: false}

	installed, err := DeployWith(context.Background(), client, rel, "holder-a")
	if err != nil {
		t.Fatalf("DeployWith() error = %v, want nil", err)
	}
	if !installed {
		t.Fatal("DeployWith() installed = false, want true for a new release")
	}
	if rel.installCalls != 1 {
		t.Fatalf("installCalls = %d, want 1", rel.installCalls)
	}
	if rel.upgradeCalls != 0 {
		t.Fatalf("upgradeCalls = %d, want 0", rel.upgradeCalls)
	}
}

func TestDeployWith_ExistingReleaseUpgrades(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: true}

	installed, err := DeployWith(context.Background(), client, rel, "holder-a")
	if err != nil {
		t.Fatalf("DeployWith() error = %v, want nil", err)
	}
	if installed {
		t.Fatal("DeployWith() installed = true, want false for an upgrade")
	}
	if rel.upgradeCalls != 1 {
		t.Fatalf("upgradeCalls = %d, want 1", rel.upgradeCalls)
	}
	if rel.installCalls != 0 {
		t.Fatalf("installCalls = %d, want 0", rel.installCalls)
	}
}

func TestDeployWith_ReleasesLockOnSuccess(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: false}

	if _, err := DeployWith(context.Background(), client, rel, "holder-a"); err != nil {
		t.Fatalf("DeployWith() error = %v, want nil", err)
	}

	// The lock must be free again: a second DeployWith call should succeed
	// rather than hitting a 409.
	rel2 := &mockReleaser{existsResult: true}
	if _, err := DeployWith(context.Background(), client, rel2, "holder-b"); err != nil {
		t.Fatalf("second DeployWith() error = %v, want nil (lock should have been released)", err)
	}
}

func TestDeployWith_ReleasesLockOnHelmFailure(t *testing.T) {
	client := fullyInstalledClient()
	rel := &mockReleaser{existsResult: false, installErr: errors.New("helm install failed")}

	_, err := DeployWith(context.Background(), client, rel, "holder-a")
	if err == nil {
		t.Fatal("DeployWith() error = nil, want the install error to propagate")
	}

	rel2 := &mockReleaser{existsResult: false}
	if _, err := DeployWith(context.Background(), client, rel2, "holder-b"); err != nil {
		t.Fatalf("second DeployWith() error = %v, want nil (lock should have been released even after a Helm failure)", err)
	}
}
