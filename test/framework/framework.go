package framework

import (
	"context"
	"fmt"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	DefaultNamespace    = "niova-csi-test"
	DefaultStorageClass = "niova-csi-sc"
	DefaultFIOImage     = "ljishen/fio:latest"
	DefaultCSINamespace = "default"
	CSIDriverName       = "csi.niova.com"
	CSIDaemonSetName    = "niova-csi-node"

	PollInterval      = 2 * time.Second
	PVCBoundTimeout   = 2 * time.Minute
	PodRunningTimeout = 3 * time.Minute
	PodDeleteTimeout  = 2 * time.Minute
)

// Framework holds state shared across tests in a suite.
type Framework struct {
	KubeClient   kubernetes.Interface
	Namespace    string
	StorageClass string
	FIOImage     string
	NodeName     string // target node for node-level tests
}

// New builds a Framework from environment variables and registers
// namespace create/delete around the test suite via BeforeSuite/AfterSuite.
func New() *Framework {
	f := &Framework{
		Namespace:    envOr("E2E_NAMESPACE", DefaultNamespace),
		StorageClass: envOr("E2E_STORAGE_CLASS", DefaultStorageClass),
		FIOImage:     envOr("E2E_FIO_IMAGE", DefaultFIOImage),
		NodeName:     os.Getenv("E2E_NODE_NAME"),
	}

	BeforeSuite(func() {
		kubeconfig := envOr("E2E_KUBECONFIG", os.Getenv("KUBECONFIG"))
		cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
		Expect(err).NotTo(HaveOccurred(), "building kubeconfig from %s", kubeconfig)

		f.KubeClient, err = kubernetes.NewForConfig(cfg)
		Expect(err).NotTo(HaveOccurred())

		f.ensureNamespace()
	})

	AfterSuite(func() {
		if f.KubeClient == nil {
			return
		}
		if f != nil && f.Namespace != "" {
			err := f.CleanupTestNamespace(f.Namespace)
			Expect(err).NotTo(HaveOccurred(), fmt.Sprintf("Failed to clean up namespace %s after test", f.Namespace))
		}

		ctx := context.Background()
		_ = f.KubeClient.CoreV1().Namespaces().Delete(ctx, f.Namespace, metav1.DeleteOptions{})

		// Synchronously wait until the namespace is completely removed from the cluster
		_ = wait.PollImmediate(PollInterval, 1*time.Minute, func() (bool, error) {
			_, err := f.KubeClient.CoreV1().Namespaces().Get(ctx, f.Namespace, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, nil
		})
	})

	return f
}

func (f *Framework) ensureNamespace() {
	ctx := context.Background()
	existingNs, err := f.KubeClient.CoreV1().Namespaces().Get(ctx, f.Namespace, metav1.GetOptions{})
	if err == nil {
		if existingNs.Status.Phase == corev1.NamespaceTerminating {
			Logf("Namespace %s is terminating; waiting for completion...", f.Namespace)
			err = wait.PollImmediate(PollInterval, 1*time.Minute, func() (bool, error) {
				_, getErr := f.KubeClient.CoreV1().Namespaces().Get(ctx, f.Namespace, metav1.GetOptions{})
				if apierrors.IsNotFound(getErr) {
					return true, nil
				}
				return false, nil
			})
			Expect(err).NotTo(HaveOccurred(), "timed out waiting for old namespace %s to terminate", f.Namespace)
		} else {
			// Namespace exists and is active
			return
		}
	}

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: f.Namespace}}
	_, err = f.KubeClient.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	Expect(err).NotTo(HaveOccurred(), "creating test namespace %s", f.Namespace)
}

// CleanupTestNamespace deletes Pods -> PVCs -> VolumeAttachments -> PVs -> Namespace.
// Each step waits for Kubernetes to finish the deletion and strips finalizers only from objects still left after a timeout.
func (f *Framework) CleanupTestNamespace(nsName string) error {
	ctx := context.Background()
	grace := int64(0)

	Logf("[CLEANUP] Starting strict ordered teardown for namespace: %s", nsName)

	var pvNames []string
	pvSet := map[string]bool{}
	if pvs, err := f.KubeClient.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{}); err == nil {
		for _, pv := range pvs.Items {
			if pv.Spec.ClaimRef != nil && pv.Spec.ClaimRef.Namespace == nsName {
				pvNames = append(pvNames, pv.Name)
				pvSet[pv.Name] = true
			}
		}
	}

	// kubelet unstages a volume only once no pod uses it.
	var podNames []string
	if pods, err := f.KubeClient.CoreV1().Pods(nsName).List(ctx, metav1.ListOptions{}); err == nil {
		for _, pod := range pods.Items {
			podNames = append(podNames, pod.Name)
		}
	}
	pods := f.KubeClient.CoreV1().Pods(nsName)
	removeAll(ctx, "POD", podNames, PodDeleteTimeout,
		func(ctx context.Context, n string) error {
			return pods.Delete(ctx, n, metav1.DeleteOptions{GracePeriodSeconds: &grace})
		},
		func(ctx context.Context, n string) error { _, err := pods.Get(ctx, n, metav1.GetOptions{}); return err },
		nil)

	var pvcNames []string
	if pvcList, err := f.KubeClient.CoreV1().PersistentVolumeClaims(nsName).List(ctx, metav1.ListOptions{}); err == nil {
		for _, pvc := range pvcList.Items {
			pvcNames = append(pvcNames, pvc.Name)
		}
	}
	pvcs := f.KubeClient.CoreV1().PersistentVolumeClaims(nsName)
	removeAll(ctx, "PVC", pvcNames, 1*time.Minute,
		func(ctx context.Context, n string) error { return pvcs.Delete(ctx, n, metav1.DeleteOptions{}) },
		func(ctx context.Context, n string) error { _, err := pvcs.Get(ctx, n, metav1.GetOptions{}); return err },
		func(ctx context.Context, n string) error {
			_, err := pvcs.Patch(ctx, n, types.MergePatchType, noFinalizers, metav1.PatchOptions{})
			return err
		})

	// csi-attacher cannot detach once the PV is gone, so the VolumeAttachment would stay forever.
	var vaNames []string
	if vaList, err := f.KubeClient.StorageV1().VolumeAttachments().List(ctx, metav1.ListOptions{}); err == nil {
		for _, va := range vaList.Items {
			if pv := va.Spec.Source.PersistentVolumeName; pv != nil && pvSet[*pv] {
				vaNames = append(vaNames, va.Name)
			}
		}
	}
	vas := f.KubeClient.StorageV1().VolumeAttachments()
	removeAll(ctx, "VA", vaNames, 2*time.Minute,
		func(ctx context.Context, n string) error { return vas.Delete(ctx, n, metav1.DeleteOptions{}) },
		func(ctx context.Context, n string) error { _, err := vas.Get(ctx, n, metav1.GetOptions{}); return err },
		func(ctx context.Context, n string) error {
			_, err := vas.Patch(ctx, n, types.MergePatchType, noFinalizers, metav1.PatchOptions{})
			return err
		})

	// The provisioner calls DeleteVolume for a released PV; stripping its finalizer first leaks the niova volume.
	pvClient := f.KubeClient.CoreV1().PersistentVolumes()
	removeAll(ctx, "PV", pvNames, 2*time.Minute,
		func(ctx context.Context, n string) error { return pvClient.Delete(ctx, n, metav1.DeleteOptions{}) },
		func(ctx context.Context, n string) error {
			_, err := pvClient.Get(ctx, n, metav1.GetOptions{})
			return err
		},
		func(ctx context.Context, n string) error {
			_, err := pvClient.Patch(ctx, n, types.MergePatchType, noFinalizers, metav1.PatchOptions{})
			return err
		})

	Logf("[CLEANUP] [NS] Deleting namespace %s", nsName)
	_ = f.KubeClient.CoreV1().Namespaces().Delete(ctx, nsName, metav1.DeleteOptions{GracePeriodSeconds: &grace})

	return wait.PollImmediateWithContext(ctx, 2*time.Second, 30*time.Second, func(ctx context.Context) (bool, error) {
		ns, err := f.KubeClient.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			Logf("[CLEANUP] [NS] Namespace %s completely purged.", nsName)
			return true, nil
		}

		if err == nil && ns.Status.Phase == corev1.NamespaceTerminating {
			Logf("[CLEANUP] [NS] Namespace %s stuck in Terminating; clearing spec finalizers...", nsName)
			nsPatchPayload := []byte(`{"spec":{"finalizers":[]}}`)
			_, _ = f.KubeClient.CoreV1().Namespaces().Patch(
				ctx, nsName, types.MergePatchType, nsPatchPayload, metav1.PatchOptions{}, "finalize")
		}
		return false, nil
	})
}

var noFinalizers = []byte(`{"metadata":{"finalizers":null}}`)

// removeAll deletes every named object and waits up to timeout for them to go.
// strip, if set, removes the finalizers of an object still left after timeout.
func removeAll(ctx context.Context, kind string, names []string, timeout time.Duration,
	del, get, strip func(context.Context, string) error) {
	if len(names) == 0 {
		return
	}
	for _, n := range names {
		Logf("[CLEANUP] [%s] Processing %s", kind, n)
		if err := del(ctx, n); err != nil && !apierrors.IsNotFound(err) {
			Logf("[CLEANUP] [%s] Warning: deleting %s: %v", kind, n, err)
		}
	}

	left := func(ctx context.Context) []string {
		var l []string
		for _, n := range names {
			if !apierrors.IsNotFound(get(ctx, n)) {
				l = append(l, n)
			}
		}
		return l
	}
	gone := func(ctx context.Context) (bool, error) { return len(left(ctx)) == 0, nil }

	if wait.PollImmediateWithContext(ctx, PollInterval, timeout, gone) == nil {
		Logf("[CLEANUP] [%s] Successfully deleted %d", kind, len(names))
		return
	}
	stuck := left(ctx)
	if strip == nil {
		Logf("[CLEANUP] [%s] Warning: still present after %v: %v", kind, timeout, stuck)
		return
	}
	Logf("[CLEANUP] [%s] Still present after %v, removing finalizers: %v", kind, timeout, stuck)
	for _, n := range stuck {
		_ = strip(ctx, n)
		_ = del(ctx, n)
	}
	if wait.PollImmediateWithContext(ctx, PollInterval, 30*time.Second, gone) != nil {
		Logf("[CLEANUP] [%s] Warning: still present after removing finalizers: %v", kind, left(ctx))
	}
}

// Logf emits a GinkgoWriter log line prefixed with a timestamp.
func Logf(format string, args ...interface{}) {
	fmt.Fprintf(GinkgoWriter, "[%s] "+format+"\n",
		append([]interface{}{time.Now().Format("15:04:05")}, args...)...)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
