import { consumerLabel } from './minimal-demo-network.mjs';

export const fixtureLabel = { 'app.kubernetes.io/part-of': 'fleetiq-network-probe' };
const portName = 'probe';
const listener = `import select, socket, sys
listeners = []
for port in sys.argv[1:]:
    server = socket.socket()
    server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    server.bind(('0.0.0.0', int(port)))
    server.listen(8)
    listeners.append(server)
while True:
    for server in select.select(listeners, [], [])[0]:
        conn, _ = server.accept()
        conn.close()`;

export function networkProbePod(
  consumer,
  image,
  {
    role,
    labels,
    namespace,
    serviceAccountName = 'default',
    ports = [],
    program = listener,
  },
) {
  return {
    apiVersion: 'v1',
    kind: 'Pod',
    metadata: {
      name: `network-probe-${role}`,
      namespace,
      labels: { ...fixtureLabel, ...labels },
    },
    spec: {
      automountServiceAccountToken: false,
      serviceAccountName,
      dnsPolicy: 'ClusterFirst',
      enableServiceLinks: false,
      restartPolicy: 'Never',
      activeDeadlineSeconds: 600,
      terminationGracePeriodSeconds: 1,
      nodeSelector: {
        [consumerLabel]: consumer,
        'k8s-infrastructure.io/role': 'worker',
      },
      securityContext: {
        runAsNonRoot: true,
        runAsUser: 65532,
        runAsGroup: 65532,
        seccompProfile: { type: 'RuntimeDefault' },
      },
      containers: [
        {
          name: 'probe',
          image,
          imagePullPolicy: 'Never',
          command: [
            'python',
            '-I',
            '-B',
            '-c',
            ...(ports.length
              ? [program, ...ports.map(String)]
              : ['import time; time.sleep(600)']),
          ],
          securityContext: {
            allowPrivilegeEscalation: false,
            readOnlyRootFilesystem: true,
            capabilities: { drop: ['ALL'] },
          },
          resources: {
            requests: { cpu: '5m', memory: '16Mi' },
            limits: { cpu: '100m', memory: '32Mi' },
          },
          ...(ports.length
            ? {
                ports: ports.map((containerPort, index) => ({
                  name: index === 0 ? portName : `${portName}-${index}`,
                  containerPort,
                })),
                readinessProbe: {
                  tcpSocket: { port: portName },
                  periodSeconds: 2,
                  timeoutSeconds: 1,
                },
              }
            : {}),
        },
      ],
    },
  };
}
