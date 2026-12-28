# Plugin Store

Use **Plugin Store** in the wire-pod dashboard to add, update, disable,
or remove packs of spoken custom commands. Import a `.wpplugin` file
directly or configure an HTTPS catalog URL and select **Refresh**.
Catalog downloads must resolve to public addresses. The store uses the
dashboard's existing access controls.

A pack is a ZIP containing a root `manifest.json` with the
`wirepod_plugin_bundle` schema, an ID, an integer version, and a list of
custom intents. Executable files, executable intent fields, and
phrases that would take over a built-in command are rejected. Native Go
plugins are a separate installation path.

Build a pack from its manifest using
`chipper/plugin-catalog/build-bundle.sh path/to/manifest.json`. For
catalog distribution, serve a JSON document with
`"schema": "wirepod_plugin_catalog"`, `"version": 1`, and a `plugins`
array. Each entry includes `id`, `version`, and an HTTPS `bundleUrl`.
Supply `bundleSha256` with the bundle's SHA-256 digest.

Set `WIREPOD_PLUGIN_CATALOG_URL` to preconfigure a catalog for an
installation. Operators can override it in the dashboard. With no
catalog configured, local bundle import works independently.
