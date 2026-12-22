# FleetIQ deployment

Development and repository verification are supported on Linux. The local
Compose installation runs the FleetIQ web build, Rust backend and PostgreSQL
behind one loopback HTTPS origin.

## Start here

Open the [FleetIQ operator book](book/minimal-demo/index.html) in a browser from
your checkout. Choose local Compose, the disposable Kubernetes demo, retained
D06 preparation or release maintenance.

- [Architecture and trust boundaries](ARCHITECTURE.md)
- [Contributor workflow and verification](CONTRIBUTING.md)
- [Documentation map](docs/README.md)
- [Isolated MQTT laboratory](harness/mqtt/README.md)
- [Delivery plan and qualification boundary](docs/exec-plans/active/m02-development-installation.md)
- [Kubernetes package contracts and offline preview](docs/operations/kubernetes-packages.md)
- [Kubernetes GitOps delivery plan](docs/exec-plans/active/kubernetes-gitops-deployment.md)
