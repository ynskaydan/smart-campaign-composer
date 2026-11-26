# Smart Campaign Composer

## Known limitations

- `npm audit` reports 5 moderate findings in dev/test dependencies only (`@vue/test-utils` → js-beautify → editorconfig → glob GHSA-3g3m-2fjr-6pw4, minimatch GHSA-g3hv-75wg-m249).
  They are accepted: they are not in the app build, and the npm fix is a downgrade. `make audit` fails only on high or critical.
