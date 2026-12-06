"""Link shared npm dependencies into the consumer's node_modules."""

load("@aspect_rules_js//js:providers.bzl", "JsInfo")

# buildifier: disable=bzl-visibility
load("@aspect_rules_js//npm/private:npm_link_package_store.bzl", "npm_link_package_store")

def _package_store_impl(ctx):
    js_info = ctx.attr.src[JsInfo]
    stores = js_info.npm_package_store_infos.to_list()
    if len(stores) != 1:
        fail("Expected one npm package store from {}".format(ctx.attr.src.label))
    return [ctx.attr.src[DefaultInfo], js_info, stores[0]]

_package_store = rule(
    implementation = _package_store_impl,
    attrs = {"src": attr.label(mandatory = True, providers = [JsInfo])},
)

def npm_dependency(name, src):
    """Link a shared dependency into this Bazel package.

    Args:
        name: The node_modules path for the package.
        src: The shared alias for the package.
    """
    store = name + "/seph_store"
    _package_store(
        name = store,
        src = src,
        tags = ["manual"],
        visibility = ["//visibility:private"],
    )
    npm_link_package_store(
        name = name,
        src = ":" + store,
        tags = ["manual"],
        visibility = ["//visibility:private"],
    )
