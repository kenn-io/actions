variable "VERSION" { default = "dev" }
variable "OCI_VERSION" { default = "dev" }
variable "REVISION" { default = "unknown" }
variable "BUILD_DATE" { default = "" }
variable "OCI_OUTPUT_DIR" { default = "./dist" }

group "oci" {
  targets = ["bundles"]
}

target "base" {}

target "bundles" {
  contexts = { base = "target:base" }
  name = "oci-${platform.architecture}"
  matrix = {
    platform = [
      { os = "linux", architecture = "arm64" },
      { os = "linux", architecture = "amd64" },
    ]
  }
  platforms = ["${platform.os}/${platform.architecture}"]
  args      = { VERSION = trimprefix(VERSION, "v") }
  labels = {
    "org.opencontainers.image.created"  = BUILD_DATE
    "org.opencontainers.image.revision" = REVISION
    "org.opencontainers.image.source"   = "https://github.com/example/platform"
    "org.opencontainers.image.title"    = "Example"
    "org.opencontainers.image.version"  = OCI_VERSION
  }
  output = [{ type = "oci", dest = "${OCI_OUTPUT_DIR}/${platform.architecture}.oci.tar" }]
}
