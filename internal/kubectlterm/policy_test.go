package kubectlterm

import (
	"slices"
	"strings"
	"testing"
)

func TestParseAcceptsKubectlAgainstTheChild(t *testing.T) {
	for line, want := range map[string]Command{
		"kubectl get pods -A":              {Verb: "get", Args: []string{"get", "pods", "-A"}},
		"kc -n infra get po -o wide":       {Verb: "get", Args: []string{"-n", "infra", "get", "po", "-o", "wide"}},
		"get nodes":                        {Verb: "get", Args: []string{"get", "nodes"}},
		"k logs -f --tail=20 web-0 -c app": {Verb: "logs", Args: []string{"logs", "-f", "--tail=20", "web-0", "-c", "app"}},
		"kubectl logs -pf web-0":           {Verb: "logs", Args: []string{"logs", "-pf", "web-0"}},
		`kubectl get po -o jsonpath='{.items[*].metadata.name}'`: {Verb: "get", Args: []string{"get", "po", "-o", "jsonpath={.items[*].metadata.name}"}},
		`kubectl get po -l "app in (a, b)" -o go-template --template="{{len .items}}"`: {Verb: "get",
			Args: []string{"get", "po", "-l", "app in (a, b)", "-o", "go-template", "--template={{len .items}}"}},
		"kubectl describe node edge-a":               {Verb: "describe", Args: []string{"describe", "node", "edge-a"}},
		"kubectl rollout status deploy/web -n infra": {Verb: "rollout", Args: []string{"rollout", "status", "deploy/web", "-n", "infra"}},
		"kubectl auth can-i delete pods":             {Verb: "auth", Args: []string{"auth", "can-i", "delete", "pods"}},
		"kubectl delete --help":                      {Verb: "delete", Args: []string{"delete", "--help"}},
		"kubectl --help":                             {Verb: "help", Args: []string{"--help"}},
		"kubectl exec -it web-0 -- sh -c 'ls | wc -l; echo $HOME > /tmp/x'": {Verb: "exec",
			Args: []string{"exec", "-it", "web-0", "--", "sh", "-c", "ls | wc -l; echo $HOME > /tmp/x"}},
		"kubectl exec web-0 -- cat --kubeconfig -f /etc/passwd": {Verb: "exec", Args: []string{"exec", "web-0", "--", "cat", "--kubeconfig", "-f", "/etc/passwd"}},
		"kubectl debug node/edge-a -it --image=busybox --profile=sysadmin": {Verb: "debug", Mutating: true, Confirm: true,
			Args: []string{"debug", "node/edge-a", "-it", "--image=busybox", "--profile=sysadmin"}},
		"kubectl delete pod web-0 -n infra --grace-period=0": {Verb: "delete", Mutating: true, Confirm: true,
			Args: []string{"delete", "pod", "web-0", "-n", "infra", "--grace-period=0"}},
		"kubectl edit cm app -n infra": {Verb: "edit", Mutating: true, Args: []string{"edit", "cm", "app", "-n", "infra"}},
		"kubectl apply -f -":           {Verb: "apply", Mutating: true, Confirm: true, Args: []string{"apply", "-f", "-"}},
		// A dry run counts where nothing in front of it could take it as a value.
		"kubectl apply -f- --dry-run=server":       {Verb: "apply", Mutating: true, Confirm: true, Args: []string{"apply", "-f-", "--dry-run=server"}},
		"kubectl apply -f - --dry_run=server":      {Verb: "apply", Mutating: true, Args: []string{"apply", "-f", "-", "--dry_run=server"}},
		"kubectl delete pod web-0 --dry-run=false": {Verb: "delete", Mutating: true, Confirm: true, Args: []string{"delete", "pod", "web-0", "--dry-run=false"}},
		"kubectl label po web-0 a=b --field-manager --dry-run": {Verb: "label", Mutating: true, Confirm: true,
			Args: []string{"label", "po", "web-0", "a=b", "--field-manager", "--dry-run"}},
		// So does a help flag, and only in front of "--".
		"kubectl -h delete pod web-0": {Verb: "delete", Args: []string{"-h", "delete", "pod", "web-0"}},
		"kubectl label po web-0 a=b --field-manager -h": {Verb: "label", Mutating: true, Confirm: true,
			Args: []string{"label", "po", "web-0", "a=b", "--field-manager", "-h"}},
		"kubectl run tmp --image=busybox --rm -it --command -- du -h /": {Verb: "run", Mutating: true, Confirm: true,
			Args: []string{"run", "tmp", "--image=busybox", "--rm", "-it", "--command", "--", "du", "-h", "/"}},
		"kubectl debug node/edge-a -it --image=busybox -- df --help": {Verb: "debug", Mutating: true, Confirm: true,
			Args: []string{"debug", "node/edge-a", "-it", "--image=busybox", "--", "df", "--help"}},
		"kubectl exec web-0 -c app -it -- sh": {Verb: "exec", Args: []string{"exec", "web-0", "-c", "app", "-it", "--", "sh"}},
		"kubectl create job once --image=busybox -- date": {Verb: "create", Mutating: true, Confirm: true,
			Args: []string{"create", "job", "once", "--image=busybox", "--", "date"}},
		"kubectl --namespace=infra -v 6 get po":        {Verb: "get", Args: []string{"--namespace=infra", "-v", "6", "get", "po"}},
		"kubectl --request-timeout 5s get po":          {Verb: "get", Args: []string{"--request-timeout", "5s", "get", "po"}},
		"kubectl delete -Rf - --dry-run=none":          {Verb: "delete", Mutating: true, Confirm: true, Args: []string{"delete", "-Rf", "-", "--dry-run=none"}},
		"kubectl create --filename=- --dry-run":        {Verb: "create", Mutating: true, Args: []string{"create", "--filename=-", "--dry-run"}},
		`kubectl patch cm app -p '{"data":{"a":"b"}}'`: {Verb: "patch", Mutating: true, Confirm: true, Args: []string{"patch", "cm", "app", "-p", `{"data":{"a":"b"}}`}},
		"kubectl rollout restart ds/nginx -n infra":    {Verb: "rollout", Mutating: true, Confirm: true, Args: []string{"rollout", "restart", "ds/nginx", "-n", "infra"}},
		"kubectl scale deploy web --replicas=0":        {Verb: "scale", Mutating: true, Confirm: true, Args: []string{"scale", "deploy", "web", "--replicas=0"}},
		"kubectl create secret generic db --from-literal=password=p@ss": {Verb: "create", Mutating: true, Confirm: true,
			Args: []string{"create", "secret", "generic", "db", "--from-literal=password=p@ss"}},
		"kubectl cordon edge-a": {Verb: "cordon", Mutating: true, Confirm: true, Args: []string{"cordon", "edge-a"}},
	} {
		got, err := Parse(line)
		if err != nil || got.Verb != want.Verb || got.Mutating != want.Mutating || got.Confirm != want.Confirm || !slices.Equal(got.Args, want.Args) {
			t.Errorf("%s\n got %+v, %v\nwant %+v", line, got, err, want)
		}
	}
}

func TestParseRefusesEverythingElse(t *testing.T) {
	for line, hint := range map[string]string{
		// Not kubectl, or a subcommand that works on the dashboard host.
		"": "只能运行 kubectl", "ls -la": "只能运行 kubectl", "bash": "只能运行 kubectl", "kubectl": "只能运行 kubectl",
		"sh -c 'kubectl get po'": "只能运行 kubectl", "kubectl-clusternet get po": "只能运行 kubectl", "kubectl -n infra": "只能运行 kubectl",
		"kubectl cp web-0:/etc/passwd /tmp/x": "只能运行 kubectl", "kubectl proxy --port=8001": "只能运行 kubectl",
		"kubectl port-forward po/web 8080:80": "只能运行 kubectl", "kubectl plugin list": "只能运行 kubectl",
		"kubectl config view --raw": "只能运行 kubectl", "kubectl kustomize /etc": "只能运行 kubectl", "kubectl whoami-plugin": "只能运行 kubectl",
		// Shell syntax.
		"kubectl get po | grep web": "不支持管道", "kubectl get po; id": "不支持管道", "kubectl get po && id": "不支持管道",
		"kubectl get po > /tmp/out": "不支持管道", "kubectl apply -f - < /etc/passwd": "不支持管道", "kubectl get po `id`": "不支持管道",
		"kubectl get po $(id)": "不支持管道", "kubectl get po $HOME": "不支持管道", "kubectl get po\nid": "不支持管道",
		`kubectl get po "unterminated`: "引号", `kubectl get po 'unterminated`: "引号", `kubectl get po \`: "引号",
		// Another cluster or identity.
		"kubectl get po --kubeconfig /Users/me/.kube/config": "身份由看台决定", "kubectl --kubeconfig=/dev/null get secrets -A": "身份由看台决定",
		"kubectl get po --server https://parent.invalid": "身份由看台决定", "kubectl get po -s https://parent.invalid": "身份由看台决定",
		"kubectl get po -As https://parent.invalid": "身份由看台决定", "kubectl get po --context=other": "身份由看台决定",
		"kubectl get po --token abc": "身份由看台决定", "kubectl get po --as=system:admin": "身份由看台决定",
		"kubectl get po --as-group=system:masters": "身份由看台决定", "kubectl get po --user admin": "身份由看台决定",
		"kubectl get po --cluster other": "身份由看台决定", "kubectl get po --insecure-skip-tls-verify": "身份由看台决定",
		"kubectl get po --certificate-authority=/tmp/ca": "身份由看台决定", "kubectl get po --client-key /tmp/k": "身份由看台决定",
		// Files of the dashboard host.
		"kubectl apply -f /etc/passwd": "不读写看台所在机器上的文件", "kubectl apply -f=/etc/passwd": "不读写看台所在机器上的文件",
		"kubectl apply -f/etc/passwd": "不读写看台所在机器上的文件", "kubectl apply -Rf /etc": "不读写看台所在机器上的文件",
		"kubectl apply --filename /etc/passwd": "不读写看台所在机器上的文件", "kubectl apply --filename=https://example.invalid/x.yaml": "不读写看台所在机器上的文件",
		"kubectl apply -f": "不读写看台所在机器上的文件", "kubectl delete -f ./all.yaml": "不读写看台所在机器上的文件",
		"kubectl apply -k /srv/app": "不读写看台所在机器上的文件", "kubectl apply --kustomize=.": "不读写看台所在机器上的文件",
		"kubectl create cm leak --from-file=/var/run/secrets/kubernetes.io/serviceaccount/token": "不读写看台所在机器上的文件",
		"kubectl create secret generic leak --from-env-file /proc/self/environ":                  "不读写看台所在机器上的文件",
		"kubectl create secret tls t --cert=/a --key=/b":                                         "不读写看台所在机器上的文件",
		"kubectl patch cm app --patch-file /tmp/p":                                               "不读写看台所在机器上的文件", "kubectl cluster-info dump --output-directory=/tmp/d": "不读写看台所在机器上的文件",
		"kubectl get po --cache-dir /tmp/c": "不读写看台所在机器上的文件", "kubectl get po --profile=cpu": "不读写看台所在机器上的文件",
		"kubectl get po --profile-output=/tmp/p": "不读写看台所在机器上的文件", "kubectl get po -o go-template-file=/etc/passwd": "不读写看台所在机器上的文件",
		"kubectl get po -ojsonpath-file=/etc/passwd": "不读写看台所在机器上的文件", "kubectl get po --output custom-columns-file=/x": "不读写看台所在机器上的文件",
		// An alias of go-template-file: it would print any file of the host as its "template".
		"kubectl get ns -o templatefile=/var/run/secrets/kubernetes.io/serviceaccount/token": "不读写看台所在机器上的文件",
		"kubectl get ns -otemplatefile --template=/etc/passwd":                               "不读写看台所在机器上的文件",
		"kubectl get ns --output=templatefile=/etc/passwd":                                   "不读写看台所在机器上的文件",
		"kubectl create cm leak --from_file=/etc/passwd":                                     "不读写看台所在机器上的文件",
		"kubectl get po --cache_dir /tmp/c":                                                  "不读写看台所在机器上的文件",
		"kubectl get po --as_group=system:masters":                                           "身份由看台决定",
		// "--" ends the flags only where the argument in front of it cannot take it as a value.
		"kubectl get po -A -L -- -o go-template-file=/etc/passwd":                       "不支持 --",
		"kubectl logs web-0 -- --kubeconfig=/x":                                         "不支持 --",
		"kubectl create secret generic leak --field-manager -- --from-file=/etc/passwd": "有歧义",
		"kubectl exec web-0 -c -- --kubeconfig=/x get po":                               "有歧义",
		"kubectl run tmp --image busybox --labels -- --kubeconfig=/x":                   "有歧义",
		"kubectl create job once -it -- date":                                           "有歧义",
		// kubectl skips the word after a flag it does not know in front of the
		// subcommand, and would run the next one.
		"kubectl -l logs create -f /etc/passwd":      "子命令前面只能写",
		"kubectl --field-manager logs apply -f -":    "子命令前面只能写",
		"kubectl -A get po":                          "子命令前面只能写",
		"kubectl -- get po":                          "子命令前面只能写",
		"kubectl rollout -n prod restart deploy/api": "紧跟在 rollout 后面",
		"kubectl auth --namespace=x reconcile -f -":  "紧跟在 auth 后面",
		// Flags of newer kubectl releases.
		"kubectl debug web-0 -it --image=busybox --custom=/etc/passwd": "不读写看台所在机器上的文件",
		"kubectl get po --kuberc /tmp/rc":                              "不读写看台所在机器上的文件",
		"kubectl get po --proxy-url=http://proxy.invalid:3128":         "身份由看台决定",
		"kubectl get po --as-user-extra scopes=admin":                  "身份由看台决定",
	} {
		if got, err := Parse(line); err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("%q: %+v, %v", line, got, err)
		}
	}
}

func TestReadOnlySessionsRefuseCommandsThatChangeTheChild(t *testing.T) {
	for line, changes := range map[string]bool{
		"kubectl get po": false, "kubectl logs -f web": false, "kubectl rollout history deploy/web": false, "kubectl auth can-i '*' '*'": false,
		"kubectl delete --help": false, "kubectl top node": false, "kubectl diff -f -": false,
		"kubectl delete po web": true, "kubectl edit cm app": true, "kubectl apply -f - --dry-run=client": true, "kubectl exec web -- id": true,
		"kubectl attach web": true, "kubectl rollout undo deploy/web": true, "kubectl auth reconcile -f -": true, "kubectl label no a x=y": true,
		"kubectl run tmp --image=busybox -- du -h /": true, "kubectl debug node/a -it --image=busybox -- df -h": true,
		"kubectl rollout status deploy/web -n infra": false, "kubectl -n infra rollout history deploy/web": false,
	} {
		if cmd, err := Parse(line); err != nil || cmd.ChangesChild() != changes {
			t.Errorf("%s: %+v, %v", line, cmd, err)
		}
	}
}

func TestSummaryLeavesOutValuesThatCanBeSecrets(t *testing.T) {
	for line, want := range map[string]string{
		"kubectl delete pod web-0 -n infra --grace-period=0 --force":                                 "delete pod web-0 -n infra --grace-period=0 --force",
		"kubectl get po -l app=web -o wide":                                                          "get po -l app=web -o wide",
		"kubectl create secret generic db --from-literal=password=hunter2 --from-literal user=admin": "create secret generic db --from-literal=… --from-literal …",
		`kubectl patch secret db -p '{"stringData":{"password":"hunter2"}}' --type merge`:            "patch secret db -p … --type merge",
		"kubectl set env deploy/web API_KEY=hunter2 -c app":                                          "set env deploy/web API_KEY=… -c app",
		"kubectl exec -it web-0 -- mysql -phunter2":                                                  "exec -it web-0 -- …",
		"kubectl create secret docker-registry r --docker-username admin --docker-password hunter2":  "create secret docker-registry r --docker-username … --docker-password …",
		`kubectl patch secret db -p'{"stringData":{"password":"hunter2"}}'`:                          "patch secret db -p…",
		"kubectl set env deploy/web --env TOKEN=hunter2 -e=API=hunter2 -eKEY=hunter2":                "set env deploy/web --env … -e=… -eKEY=…",
		"kubectl logs -pf web-0 -c app --tail 20":                                                    "logs -pf web-0 -c app --tail 20",
		"kubectl delete pod web-0 --force --now -A":                                                  "delete pod web-0 --force --now -A",
		"kubectl annotate po web-0 --overwrite note=hunter2 --field-manager hunter2":                 "annotate po web-0 --overwrite note=… --field-manager …",
		"kubectl run job --image=busybox --env=TOKEN=hunter2 --overrides '{\"a\":\"hunter2\"}'":      "run job --image=… --env=… --overrides …",
	} {
		cmd, err := Parse(line)
		if err != nil || cmd.Summary() != want || strings.Contains(cmd.Summary(), "hunter2") {
			t.Errorf("%s\n got %q, %v\nwant %q", line, cmd.Summary(), err, want)
		}
	}
	long, _ := Parse("kubectl get po " + strings.Repeat("pod-with-a-long-name ", 40))
	if len(long.Summary()) > 250 {
		t.Errorf("summary of %d bytes", len(long.Summary()))
	}
}
