// biome-ignore lint/correctness/noUndeclaredVariables: Grafana injects System when loading a plugin module.
System.register(['@grafana/data', '@grafana/runtime'], (register) => {
  let DataSourcePlugin;
  let DataSourceWithBackend;
  return {
    setters: [
      (data) => {
        DataSourcePlugin = data.DataSourcePlugin;
      },
      (runtime) => {
        DataSourceWithBackend = runtime.DataSourceWithBackend;
      },
    ],
    execute() {
      class History extends DataSourceWithBackend {}
      register('plugin', new DataSourcePlugin(History));
    },
  };
});
