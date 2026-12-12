package main

import (
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chxcode/clusternet-dashboard/internal/config"
	"github.com/chxcode/clusternet-dashboard/internal/kube"
	"github.com/chxcode/clusternet-dashboard/internal/kubectlterm"
	"github.com/chxcode/clusternet-dashboard/internal/server"
)

func main() {
	// A `kubectl edit` of a command window starts this program as its editor.
	if kubectlterm.EditorRequested() {
		os.Exit(kubectlterm.RunEditor(os.Args[1:]))
	}
	cfg := config.LoadFromEnv(map[string]string{
		"BASE_PATH":  os.Getenv("BASE_PATH"),
		"PORT":       os.Getenv("PORT"),
		"STATIC_DIR": os.Getenv("STATIC_DIR"),
	})

	parent, connection, err := kube.NewRestConfig()
	var explorer *kube.Explorer
	if err == nil {
		explorer, err = kube.NewExplorerFromConfig(parent)
	}
	if err != nil {
		slog.Warn("kubernetes client unavailable; API endpoints will return empty MVP responses", "error", err)
	}

	// The shared key proves that a request passed the authenticating gateway.
	gatewayKey := ""
	if path := os.Getenv("REMOTE_DIAGNOSTICS_GATEWAY_KEY_FILE"); path != "" {
		key, err := os.ReadFile(path)
		gatewayKey = strings.TrimSpace(string(key))
		if err != nil || len(gatewayKey) < 32 || strings.ContainsAny(gatewayKey, "\r\n") {
			slog.Error("the gateway key file must hold a single-line key of at least 32 bytes")
			os.Exit(1)
		}
	}

	var remoteOption, loginOption []server.Option
	// The dashboard's own login. The password leaves the environment here, so
	// that nothing this process starts inherits it.
	username, password := os.Getenv("DASHBOARD_USERNAME"), os.Getenv("DASHBOARD_PASSWORD")
	_ = os.Unsetenv("DASHBOARD_PASSWORD")
	login := username != "" || password != ""
	if login {
		if err := server.CheckLogin(username, password); err != nil {
			slog.Error("DASHBOARD_USERNAME and DASHBOARD_PASSWORD do not make a usable login", "error", err)
			os.Exit(1)
		}
		loginOption = append(loginOption, server.WithLogin(username, password))
		slog.Info("login required", "account", username)
	}
	password = ""
	if path := os.Getenv("REMOTE_DIAGNOSTICS_CONFIG"); path != "" {
		access, err := kube.NewRemoteTransport(parent, path)
		if err != nil {
			slog.Error("invalid remote diagnostics configuration", "error", err)
			os.Exit(1)
		}
		if access.HasRemoteDiagnostics() && explorer == nil {
			slog.Error("remote diagnostics requires a parent API client")
			os.Exit(1)
		}
		if gatewayKey == "" {
			slog.Error("remote diagnostics requires a single-line gateway key of at least 32 bytes")
			os.Exit(1)
		}
		remoteOption = append(remoteOption, server.WithRemoteDiagnostics(access, gatewayKey))
	}

	editProperties := os.Getenv("ENABLE_CLUSTER_PROPERTY_EDITING") == "true"
	editLabels := os.Getenv("ENABLE_LABEL_EDITING") == "true"
	triage := os.Getenv("ENABLE_RELEASE_TRIAGE") == "true"
	syncPreferences := os.Getenv("ENABLE_PREFERENCE_SYNC") == "true"
	if syncPreferences && !login {
		slog.Warn("preference sync requires the built-in login; retaining local-only preferences")
		syncPreferences = false
	}
	preferences := kube.PreferenceStore{Namespace: os.Getenv("PREFERENCES_NAMESPACE"), Name: os.Getenv("PREFERENCES_CONFIGMAP")}
	if preferences.Namespace == "" {
		preferences.Namespace = "clusternet-system"
	}
	if preferences.Name == "" {
		preferences.Name = "clusternet-dashboard-preferences"
	}
	editCharts := os.Getenv("ENABLE_CHART_VERSION_EDITING") == "true"
	deleteReleases := os.Getenv("ENABLE_FAILED_RELEASE_DELETION") == "true"
	editSource := os.Getenv("ENABLE_CHART_SOURCE_EDITING") == "true"
	nativePublishing := os.Getenv("ENABLE_NATIVE_PUBLISHING") == "true"
	registrationDelete := os.Getenv("ENABLE_FAILED_REGISTRATION_DELETION") == "true"
	deployCharts := os.Getenv("ENABLE_CHART_DEPLOYMENT") == "true"
	store := kube.TriageStore{Namespace: os.Getenv("TRIAGE_NAMESPACE"), Name: os.Getenv("TRIAGE_CONFIGMAP"), CreateOnFirstWrite: !connection.InCluster}
	if store.Namespace == "" {
		store.Namespace = "clusternet-system"
	}
	if store.Name == "" {
		store.Name = "clusternet-dashboard-triage"
	}
	nodeTerminal := os.Getenv("ENABLE_NODE_TERMINAL") == "true"
	childKubectl := os.Getenv("ENABLE_CHILD_KUBECTL") == "true"
	host := os.Getenv("LISTEN_HOST")
	if (len(remoteOption) != 0 || nodeTerminal || childKubectl || editProperties || editLabels || syncPreferences || triage || editCharts || deleteReleases || deployCharts || editSource || nativePublishing || registrationDelete) && !connection.InCluster && host == "" {
		host = "127.0.0.1"
	}
	if nodeTerminal || childKubectl {
		// Both features reach every registered child with its deployer
		// credential. Serve them to a local operator on loopback, to the
		// account that signed in, or to listed identities behind the
		// authenticating gateway, and to nobody else.
		sshPort := 22
		if value := os.Getenv("NODE_TERMINAL_SSH_PORT"); value != "" {
			sshPort, _ = strconv.Atoi(value)
		}
		access, err := kube.NewNodeAccess(parent, explorer, sshPort)
		if err != nil {
			slog.Error("cannot reach child clusters for the terminal features", "error", err)
			os.Exit(1)
		}
		if loopback := host == "localhost" || net.ParseIP(host).IsLoopback(); gatewayKey == "" && !login && (connection.InCluster || !loopback) {
			slog.Error("terminal features require a login (DASHBOARD_USERNAME and DASHBOARD_PASSWORD) or REMOTE_DIAGNOSTICS_GATEWAY_KEY_FILE unless the dashboard runs locally on a loopback address")
			os.Exit(1)
		}
		listed := func(variable string) []string {
			names := strings.Split(os.Getenv(variable), ",")
			if gatewayKey != "" && strings.TrimSpace(strings.Join(names, "")) == "" {
				slog.Error("behind a gateway this feature requires a list of operators", "variable", variable)
				os.Exit(1)
			}
			return names
		}
		if nodeTerminal {
			remoteOption = append(remoteOption, server.WithNodeTerminal(access, gatewayKey, listed("NODE_TERMINAL_OPERATORS")))
			slog.Info("node terminal enabled", "gateway", gatewayKey != "", "login", login, "sshPort", sshPort)
		}
		if childKubectl {
			// The command window runs the real kubectl, and starts this
			// executable as the editor of `kubectl edit`.
			kubectl := os.Getenv("KUBECTL_PATH")
			if kubectl == "" {
				kubectl, _ = exec.LookPath("kubectl")
			}
			kubectl, _ = filepath.Abs(kubectl)
			self, err := os.Executable()
			if info, statErr := os.Stat(kubectl); err != nil || statErr != nil || info.IsDir() {
				slog.Error("the kubectl command window requires a kubectl binary: install kubectl or set KUBECTL_PATH")
				os.Exit(1)
			}
			write := os.Getenv("CHILD_KUBECTL_WRITE") == "true"
			remoteOption = append(remoteOption, server.WithKubectlTerminal(access, kubectl, self, write, gatewayKey, listed("CHILD_KUBECTL_OPERATORS")))
			slog.Info("kubectl command window enabled", "gateway", gatewayKey != "", "login", login, "write", write, "kubectl", kubectl)
		}
	}
	addr := net.JoinHostPort(host, cfg.Port)
	slog.Info("starting clusternet dashboard", "addr", addr, "basePath", cfg.BasePath)

	options := append(append(remoteOption, loginOption...), server.WithExplorer(explorer),
		server.WithParent(connection, os.Getenv("PARENT_CLUSTER_NAME")),
		server.WithReleaseDeletion(deleteReleases),
		server.WithNativePublishing(nativePublishing), server.WithFailedRegistrationDeletion(registrationDelete),
		server.WithChartDeployment(deployCharts), server.WithChartSourceEditing(editSource),
		server.WithClusterPropertyEditing(editProperties, strings.Split(os.Getenv("CLUSTER_PROPERTY_EDITING_ALLOWED_HOSTS"), ",")...),
		server.WithPreferenceSync(syncPreferences, preferences, strings.Split(os.Getenv("PREFERENCE_SYNC_ALLOWED_HOSTS"), ",")...),
		server.WithLabelEditing(editLabels, strings.Split(os.Getenv("LABEL_EDITING_ALLOWED_HOSTS"), ",")...),
		server.WithReleaseOperations(triage, editCharts, store, strings.Split(os.Getenv("WORKSPACE_WRITE_ALLOWED_HOSTS"), ",")...))
	if err := http.ListenAndServe(addr, server.New(cfg, options...)); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
