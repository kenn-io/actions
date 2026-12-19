variable "VERSION" { default = "dev" }
variable "OCI_VERSION" { default = "dev" }
variable "COMMIT" { default = "unknown" }
variable "REVISION" { default = "unknown" }
variable "BUILD_DATE" { default = "" }
variable "OCI_OUTPUT_DIR" { default = "./dist" }

target "image" {
  args = { VERSION = VERSION, COMMIT = COMMIT }
  labels = {
    "org.opencontainers.image.created"  = BUILD_DATE
    "org.opencontainers.image.revision" = REVISION
    "org.opencontainers.image.source"   = "https://github.com/example/inherited"
    "org.opencontainers.image.version"  = OCI_VERSION
  }
}

target "oci" {
  call      = "build"
  name      = "oci-${arch}"
  inherits  = ["image"]
  matrix    = { arch = ["amd64", "arm64"] }
  platforms = ["linux/${arch}"]
  output    = [{ type = "oci", dest = "${OCI_OUTPUT_DIR}/${arch}.oci.tar", "oci-mediatypes" = true }]
}
