// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2024 Steadybit GmbH

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	acorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/client-go/util/homedir"
)

var (
	globalMinikubeMutex sync.Mutex
)

type Minikube struct {
	Runtime Runtime
	Driver  string
	Profile string
	stdout  io.Writer
	stderr  io.Writer

	clientOnce   sync.Once
	Client       *kubernetes.Clientset
	ClientConfig *rest.Config
}

func newMinikube(runtime Runtime, driver string) *Minikube {
	profile := "e2e-" + string(runtime)
	stdout := prefixWriter{prefix: []byte("🧊 "), w: os.Stdout}
	stderr := prefixWriter{prefix: []byte("🧊 "), w: os.Stderr}

	return &Minikube{
		Runtime: runtime,
		Driver:  driver,
		Profile: profile,
		stdout:  &stdout,
		stderr:  &stderr,
	}
}

func (m *Minikube) start(args ...string) error {
	globalMinikubeMutex.Lock()
	defer globalMinikubeMutex.Unlock()

	args = append(
		[]string{
			"start",
			"--keep-context",
			fmt.Sprintf("--container-runtime=%s", string(m.Runtime)),
			fmt.Sprintf("--driver=%s", m.Driver),
		}, args...,
	)
	if m.Runtime == "cri-o" && m.Driver == "docker" {
		args = append(args, "--cni=bridge")
	}

	start := time.Now()
	if err := m.command(args...).Run(); err != nil {
		return err
	}
	log.Info().TimeDiff("duration", time.Now(), start).Msg("minikube started")
	return nil
}

func (m *Minikube) GetClient() *kubernetes.Clientset {
	if m.Client == nil {
		m.clientOnce.Do(func() {
			client, config, err := createKubernetesClient(m.Profile)
			if err != nil {
				log.Fatal().Err(err).Msg("failed to create kubernetes client")
			}
			m.Client = client
			m.ClientConfig = config
		})
	}
	return m.Client
}

func (m *Minikube) Config() *rest.Config {
	if m.ClientConfig == nil {
		m.GetClient()
	}
	return m.ClientConfig
}

func (m *Minikube) GetRuntime() Runtime {
	return m.Runtime
}

func (m *Minikube) waitForDefaultServiceAccount() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return errors.New("the serviceaccount 'default' was not created")
		case <-time.After(200 * time.Millisecond):
			if _, err := m.GetClient().CoreV1().ServiceAccounts("default").Get(context.Background(), "default", metav1.GetOptions{}); err == nil {
				return nil
			}
		}
	}
}

func (m *Minikube) waitForDNSReady(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	start := time.Now()

	// First, wait for CoreDNS pods to be Running
	pods, err := m.WaitForDeploymentPhase(
		&metav1.ObjectMeta{Name: "coredns", Namespace: "kube-system"},
		corev1.PodRunning,
		"k8s-app=kube-dns",
		timeout,
	)
	if err != nil {
		return fmt.Errorf("coredns pods not running: %w", err)
	}

	// Then wait for CoreDNS pods to be Ready (readiness probe passed)
	remaining := timeout - time.Since(start)
	if remaining <= 0 {
		remaining = 10 * time.Second
	}
	for _, pod := range pods {
		if err := m.WaitForPodReady(pod.GetObjectMeta(), remaining); err != nil {
			return fmt.Errorf("coredns pod %s not ready: %w", pod.Name, err)
		}
	}

	// Finally, wait for kube-dns service to have ready endpoints.
	// This ensures kube-proxy has updated iptables rules to route DNS traffic.
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("kube-dns endpoints not ready within %s", timeout)
		case <-time.After(500 * time.Millisecond):
			endpoints, epErr := m.GetClient().CoreV1().Endpoints("kube-system").Get(context.Background(), "kube-dns", metav1.GetOptions{})
			if epErr != nil {
				continue
			}
			for _, subset := range endpoints.Subsets {
				if len(subset.Addresses) > 0 {
					log.Info().
						Int("endpoints", len(subset.Addresses)).
						TimeDiff("duration", time.Now(), start).
						Msg("kube-dns is ready")
					return nil
				}
			}
		}
	}
}

func (m *Minikube) delete() error {
	globalMinikubeMutex.Lock()
	defer globalMinikubeMutex.Unlock()
	log.Info().Msg("Deleting Minikube")
	return m.command("delete").Run()
}

func (m *Minikube) cp(src, dst string) error {
	return m.command(m.Profile, "cp", src, dst).Run()
}

func (m *Minikube) SshExec(arg ...string) *exec.Cmd {
	return m.command(append([]string{"ssh", "--"}, arg...)...)
}

func (m *Minikube) LoadImage(image string) error {
	return m.command("image", "load", image).Run()
}

func (m *Minikube) command(arg ...string) *exec.Cmd {
	return m.commandContext(context.Background(), arg...)
}

func (m *Minikube) commandContext(ctx context.Context, arg ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "minikube", append([]string{"-p", m.Profile}, arg...)...)
	cmd.Stdout = m.stdout
	cmd.Stderr = m.stderr
	return cmd
}

type WithMinikubeTestCase struct {
	Name string
	Test func(t *testing.T, minikube *Minikube, e *Extension)
}

type ExtensionFactory interface {
	CreateImage() error
	Start(minikube *Minikube) (*Extension, error)
}

type MinikubeOpts struct {
	runtimes   []Runtime
	driver     string
	afterStart func(m *Minikube) error
	startArgs  []string
}

var defaultMiniKubeOpts = MinikubeOpts{
	runtimes: []Runtime{RuntimeContainerd},
	driver:   "docker",
}

func DefaultMinikubeOpts() MinikubeOpts {
	return defaultMiniKubeOpts
}

// AfterStart the after start callback will be called *after* the minikube cluster and *before* the extension is started.
func (o MinikubeOpts) AfterStart(f func(m *Minikube) error) MinikubeOpts {
	o.afterStart = chain(o.afterStart, f)
	return o
}

func (o MinikubeOpts) WithRuntimes(runtimes ...Runtime) MinikubeOpts {
	o.runtimes = runtimes
	return o
}

func (o MinikubeOpts) WithDriver(driver string) MinikubeOpts {
	o.driver = driver
	return o
}

func (o MinikubeOpts) WithStartArgs(args ...string) MinikubeOpts {
	o.startArgs = args
	return o
}

func chain(a func(m *Minikube) error, b func(m *Minikube) error) func(m *Minikube) error {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return func(m *Minikube) error {
		if err := a(m); err != nil {
			return err
		}
		return b(m)
	}
}

func WithDefaultMinikube(t *testing.T, ext ExtensionFactory, testCases []WithMinikubeTestCase) {
	WithMinikube(t, DefaultMinikubeOpts(), ext, testCases)
}

func WithMinikube(t *testing.T, mOpts MinikubeOpts, extFactory ExtensionFactory, testCases []WithMinikubeTestCase) {
	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05.000"})

	wg := sync.WaitGroup{}
	wg.Go(func() {
		err := extFactory.CreateImage()
		if err != nil {
			log.Fatal().Msgf("failed to create extension executable: %v", err)
		}
	})

	for _, runtime := range mOpts.runtimes {
		t.Run(string(runtime), func(t *testing.T) {
			minikube := newMinikube(runtime, mOpts.driver)
			_ = minikube.delete()

			err := minikube.start(mOpts.startArgs...)
			if err != nil {
				log.Fatal().Msgf("failed to start Minikube: %v", err)
			}
			defer func() { _ = minikube.delete() }()

			if err := minikube.waitForDefaultServiceAccount(); err != nil {
				t.Fatal("service account didn't show up", err)
			}

			if mOpts.afterStart != nil {
				if err := mOpts.afterStart(minikube); err != nil {
					t.Fatal("failed to run afterStart", err)
				}
			}

			if dnsErr := minikube.waitForDNSReady(2 * time.Minute); dnsErr != nil {
				t.Fatal("DNS not ready:", dnsErr)
			}

			wg.Wait()
			extension, err := extFactory.Start(minikube)
			if err == nil {
				defer func() { _ = extension.stop() }()
			}
			require.NoError(t, err)

			for _, tc := range testCases {
				t.Run(tc.Name, func(t *testing.T) {
					tc.Test(t, minikube, extension)
				})
			}

			processCoverage(extension, runtime)
		})
	}
}

func createKubernetesClient(context string) (*kubernetes.Clientset, *rest.Config, error) {
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: filepath.Join(homedir.HomeDir(), ".kube", "config")},
		&clientcmd.ConfigOverrides{CurrentContext: context},
	).ClientConfig()
	if err != nil {
		return nil, nil, err
	}

	// Inline the client certificates instead of letting client-go read them from disk. With cert
	// files client-go starts a certificate rotation controller whose loadClientCert returns
	// c.clientCert after releasing the read lock (client-go transport/cert_rotation.go:79), which
	// races with the write from a concurrent TLS handshake and fails e2e tests run with -race.
	// See https://github.com/kubernetes/kubernetes/issues/134876.
	if err := rest.LoadTLSFiles(config); err != nil {
		return nil, nil, err
	}

	client, err := kubernetes.NewForConfig(config)
	return client, config, err
}

type prefixWriter struct {
	prefix             []byte
	w                  io.Writer
	notStartWithPrefix bool
	m                  sync.Mutex
}

func (p *prefixWriter) Write(buf []byte) (n int, err error) {
	p.m.Lock()
	defer p.m.Unlock()

	if !p.notStartWithPrefix {
		p.notStartWithPrefix = true
		_, err := p.w.Write([]byte(p.prefix))
		if err != nil {
			return 0, err
		}
	}

	remainder := buf
	for {
		var c int
		if j := slices.Index(remainder, '\n'); j >= 0 {
			c, err = p.w.Write(remainder[:j+1])
			if j+1 < len(remainder) {
				_, err = p.w.Write(p.prefix)
			} else {
				p.notStartWithPrefix = false
			}
			remainder = remainder[j+1:]
		} else {
			c, err = p.w.Write(remainder)
			remainder = nil
		}
		n += c
		if len(remainder) == 0 || err != nil {
			return
		}
	}
}

type ServiceClient struct {
	client *resty.Client
	close  func()
}

func (c *ServiceClient) Close() {
	c.close()
}

func (c *ServiceClient) R() *resty.Request {
	return c.client.R()
}
func (c *ServiceClient) SetHeader(header, value string) {
	c.client.SetHeader(header, value)
}

func (m *Minikube) NewRestClientForService(service metav1.Object) (*ServiceClient, error) {
	url, cancel, err := m.TunnelService(service)
	if err != nil {
		return nil, err
	}

	client := resty.New()
	client.SetBaseURL(url)
	client.SetTimeout(3 * time.Second)

	return &ServiceClient{
		client: client,
		close:  cancel,
	}, nil
}

func (m *Minikube) TunnelService(service metav1.Object) (string, func(), error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := m.commandContext(ctx, "service", "--namespace", service.GetNamespace(), service.GetName(), "--url")
	cmd.Stdout = nil
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return "", nil, err
	}

	chUrl := make(chan string)
	go func(r io.Reader) {
		scanner := bufio.NewScanner(r)
		for {
			if !scanner.Scan() {
				return
			}
			line := scanner.Text()
			_, _ = m.stdout.Write([]byte(line))
			if strings.HasPrefix(line, "http") {
				chUrl <- line
				return
			}
		}
	}(stdout)

	err = cmd.Start()
	if err != nil {
		cancel()
		return "", nil, err
	}

	chErr := make(chan error)
	go func() { chErr <- cmd.Wait() }()

	select {
	case url := <-chUrl:
		return url, cancel, nil
	case <-time.After(10 * time.Second):
		cancel()
		return "", nil, fmt.Errorf("timed out to tunnel service")
	case err = <-chErr:
		cancel()
		if err == nil {
			return "", nil, errors.New("no tunnel url for service present")
		}
		return "", nil, fmt.Errorf("failed to tunnel service: %w", err)
	}
}

func (m *Minikube) DeleteConfigMap(namespace string, name string) error {
	// Delete the ConfigMap in Kubernetes
	return m.GetClient().CoreV1().ConfigMaps(namespace).Delete(
		context.Background(),
		name,
		metav1.DeleteOptions{},
	)
}
func (m *Minikube) CreateConfigMap(namespace string, name string, filePath string) error {
	// Read file content
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", filePath, err)
	}

	// Create ConfigMap
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Data: map[string]string{
			filepath.Base(filePath): string(content),
		},
	}

	// Create the ConfigMap in Kubernetes
	_, err = m.GetClient().CoreV1().ConfigMaps(namespace).Create(
		context.Background(),
		configMap,
		metav1.CreateOptions{},
	)

	return err
}

func (m *Minikube) CreateDeployment(deployment *appsv1.Deployment) (metav1.Object, []corev1.Pod, error) {
	applied, err := m.GetClient().AppsV1().Deployments("default").Create(context.Background(), deployment, metav1.CreateOptions{})
	if err != nil {
		return nil, nil, err
	}
	pods, err := m.WaitForDeploymentPhase(applied.GetObjectMeta(), corev1.PodRunning, fmt.Sprintf("app=%s", deployment.GetName()), 3*time.Minute)
	if err != nil {
		return nil, nil, err
	}
	return applied.GetObjectMeta(), pods, nil
}

func (m *Minikube) DeleteDeployment(deployment metav1.Object) error {
	if deployment == nil {
		return nil
	}
	return m.GetClient().AppsV1().Deployments(deployment.GetNamespace()).Delete(context.Background(), deployment.GetName(), metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
}

func (m *Minikube) CreatePod(pod *acorev1.PodApplyConfiguration) (metav1.Object, error) {
	applied, err := m.GetClient().CoreV1().Pods("default").Apply(context.Background(), pod, metav1.ApplyOptions{FieldManager: "application/apply-patch"})
	if err != nil {
		return nil, err
	}
	if err = m.WaitForPodPhase(applied.GetObjectMeta(), corev1.PodRunning, 3*time.Minute); err != nil {
		return nil, err
	}
	return applied.GetObjectMeta(), nil
}

func (m *Minikube) GetPod(pod metav1.Object) (*corev1.Pod, error) {
	return m.GetClient().CoreV1().Pods(pod.GetNamespace()).Get(context.Background(), pod.GetName(), metav1.GetOptions{})
}

func (m *Minikube) DeletePod(pod metav1.Object) error {
	if pod == nil {
		return nil
	}
	return m.GetClient().CoreV1().Pods(pod.GetNamespace()).Delete(context.Background(), pod.GetName(), metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
}

// WaitForDeploymentPhase waits until the deployment has rolled out all its pods and they have the phase, and returns
// the pods in the phase. The deployment must exist under the given name.
func (m *Minikube) WaitForDeploymentPhase(deployment metav1.Object, phase corev1.PodPhase, labelSelector string, duration time.Duration) ([]corev1.Pod, error) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	var lastState string
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("pods of deployment %s/%s did not reach phase %s: %s", deployment.GetNamespace(), deployment.GetName(), phase, lastState)
		case <-time.After(200 * time.Millisecond):
			// errors are retried until the timeout, as the deployment may not exist yet (e.g. coredns at startup)
			current, err := m.GetClient().AppsV1().Deployments(deployment.GetNamespace()).Get(ctx, deployment.GetName(), metav1.GetOptions{})
			if err != nil {
				lastState = err.Error()
				continue
			}
			listed, err := m.ListPods(ctx, deployment.GetNamespace(), labelSelector)
			if err != nil {
				lastState = err.Error()
				continue
			}
			pods, done := deploymentPodsInPhase(current, notDeleting(listed), phase)
			if done {
				return pods, nil
			}
			lastState = deploymentState(current, listed)
		}
	}
}

// deploymentPodsInPhase returns the pods in the phase, and whether the deployment rolled out and has as many pods in
// the phase as it wants. Checking the pods alone isn't enough: right after creating a deployment, its pods don't exist
// yet. Pods in other phases are left out, such as evicted ones or others matching the selector.
func deploymentPodsInPhase(deployment *appsv1.Deployment, pods []corev1.Pod, phase corev1.PodPhase) ([]corev1.Pod, bool) {
	var inPhase []corev1.Pod
	for _, pod := range pods {
		if pod.Status.Phase == phase {
			inPhase = append(inPhase, pod)
		}
	}
	desired := desiredReplicas(deployment)
	status := deployment.Status
	rolledOut := status.ObservedGeneration >= deployment.Generation && status.UpdatedReplicas == desired && status.Replicas == desired
	return inPhase, rolledOut && len(inPhase) >= int(desired)
}

func desiredReplicas(deployment *appsv1.Deployment) int32 {
	if deployment.Spec.Replicas == nil {
		return 1
	}
	return *deployment.Spec.Replicas
}

func deploymentState(deployment *appsv1.Deployment, pods []corev1.Pod) string {
	phases := make([]string, 0, len(pods))
	for _, pod := range pods {
		phases = append(phases, fmt.Sprintf("%s=%s", pod.Name, pod.Status.Phase))
	}
	status := deployment.Status
	return fmt.Sprintf("desired %d, replicas %d, updated %d, generation %d observed %d, pods [%s]", desiredReplicas(deployment), status.Replicas, status.UpdatedReplicas, deployment.Generation, status.ObservedGeneration, strings.Join(phases, ", "))
}

func (m *Minikube) WaitForPodPhase(pod metav1.Object, phase corev1.PodPhase, duration time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	var lastStatus corev1.PodStatus
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("pod %s/%s did not reach phase %s. last known: %v", pod.GetNamespace(), pod.GetName(), phase, lastStatus)
		case <-time.After(200 * time.Millisecond):
			p, err := m.GetClient().CoreV1().Pods(pod.GetNamespace()).Get(context.Background(), pod.GetName(), metav1.GetOptions{})
			if err == nil && p.Status.Phase == phase {
				return nil
			}
			lastStatus = p.Status
		}
	}
}

func (m *Minikube) WaitForPodReady(pod metav1.Object, duration time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	var lastStatus corev1.PodStatus
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("pod %s/%s did not become ready. last known: %v", pod.GetNamespace(), pod.GetName(), lastStatus)
		case <-time.After(200 * time.Millisecond):
			p, err := m.GetClient().CoreV1().Pods(pod.GetNamespace()).Get(context.Background(), pod.GetName(), metav1.GetOptions{})
			if err == nil && p.Status.Phase == corev1.PodRunning {
				for _, condition := range p.Status.Conditions {
					if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
						return nil
					}
				}
			}
			lastStatus = p.Status
		}
	}
}

func (m *Minikube) CreateService(service *acorev1.ServiceApplyConfiguration) (metav1.Object, error) {
	applied, err := m.GetClient().CoreV1().Services("default").Apply(context.Background(), service, metav1.ApplyOptions{FieldManager: "application/apply-patch"})
	if err != nil {
		return nil, err
	}
	return applied.GetObjectMeta(), nil
}

func (m *Minikube) DeleteService(service metav1.Object) error {
	if service == nil {
		return nil
	}
	return m.GetClient().CoreV1().Services(service.GetNamespace()).Delete(context.Background(), service.GetName(), metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
}

func (m *Minikube) CreateIngress(ingress *networkingv1.Ingress) (metav1.Object, error) {
	applied, err := m.GetClient().NetworkingV1().Ingresses("default").Create(context.Background(), ingress, metav1.CreateOptions{})
	if err != nil {
		return nil, err
	}
	return applied.GetObjectMeta(), nil
}

func (m *Minikube) DeleteIngress(ingress metav1.Object) error {
	if ingress == nil {
		return nil
	}
	return m.GetClient().NetworkingV1().Ingresses(ingress.GetNamespace()).Delete(context.Background(), ingress.GetName(), metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
}

// Exec executes a command in a container of a pod
// Deprecated: Use PodExec instead.
func (m *Minikube) Exec(pod metav1.Object, containername string, cmd ...string) (string, error) {
	return m.PodExec(pod, containername, cmd...)
}

func (m *Minikube) PodExec(pod metav1.Object, containername string, cmd ...string) (string, error) {
	req := m.GetClient().CoreV1().RESTClient().Post().
		Namespace(pod.GetNamespace()).
		Resource("pods").
		Name(pod.GetName()).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containername,
			Command:   cmd,
			Stdout:    true,
			Stderr:    true,
			TTY:       true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(m.Config(), "POST", req.URL())
	if err != nil {
		return "", err
	}

	var outb bytes.Buffer
	err = executor.StreamWithContext(context.Background(), remotecommand.StreamOptions{
		Stdout: &outb,
		Stderr: &outb,
		Tty:    true,
	})
	return outb.String(), err
}

func (m *Minikube) PortForward(pod metav1.Object, remotePort uint16, stopCh <-chan struct{}) (uint16, error) {
	req := m.GetClient().CoreV1().RESTClient().Post().
		Namespace(pod.GetNamespace()).
		Resource("pods").
		Name(pod.GetName()).
		SubResource("portforward")

	transport, upgrader, err := spdy.RoundTripperFor(m.Config())
	if err != nil {
		return 0, err
	}

	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, req.URL())

	readyCh := make(chan struct{})
	forwarder, err := portforward.New(dialer, []string{fmt.Sprintf("0:%d", remotePort)}, stopCh, readyCh, m.stdout, m.stderr)
	if err != nil {
		return 0, err
	}

	chErr := make(chan error)
	go func() {
		if err = forwarder.ForwardPorts(); err != nil {
			chErr <- err
		}
	}()

	select {
	case <-readyCh:
	case err := <-chErr:
		if err != nil {
			return 0, err
		}
	}

	ports, err := forwarder.GetPorts()
	if err != nil {
		return 0, err
	}

	for _, port := range ports {
		if port.Remote == remotePort {
			return port.Local, nil
		}
	}

	return 0, fmt.Errorf("port %d not forwarded", remotePort)
}

func (m *Minikube) ListPods(ctx context.Context, namespace, matchLabels string) ([]corev1.Pod, error) {
	list, err := m.GetClient().CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: matchLabels})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (m *Minikube) TailLogPrefixed(ctx context.Context, pod metav1.Object, prefix string) {
	reader, err := m.GetClient().CoreV1().Pods(pod.GetNamespace()).GetLogs(pod.GetName(), &corev1.PodLogOptions{Follow: true}).Stream(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Error().Err(err).Msg("failed to tail logs")
		}
		return
	}

	defer func() { _ = reader.Close() }()

	_, err = io.Copy(&prefixWriter{prefix: []byte(prefix), w: os.Stdout}, reader)
	if err != nil {
		log.Error().Err(err).Msg("failed to tail logs")
	}
}
func (m *Minikube) TailLog(ctx context.Context, pod metav1.Object) {
	m.TailLogPrefixed(ctx, pod, "📦 ")
}

func (m *Minikube) BuildImage(url string, tag string) error {
	if m.Runtime == "containerd" {
		//image build not working for containerd in minikube. We load outside and load
		log.Info().Msg("Image build not working for containerd in minikube. We load outside and load")
		cmd := exec.Command("docker", "build", url, "-t", tag)
		log.Info().Msgf("Running: %v", cmd.String())
		cmd.Stdout = m.stdout
		cmd.Stderr = m.stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		return m.LoadImage(tag)
	}
	command := m.command("image", "build", url, "-t", tag)
	log.Info().Msgf("Running: %v", command.String())
	return command.Run()
}

func (m *Minikube) PullImage(image string) error {
	command := m.command("image", "pull", image)
	log.Info().Msgf("Running: %v", command.String())
	return command.Run()
}
