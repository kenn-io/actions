def expect($field; $actual; $expected):
  if $actual == $expected then .
  else error("\($field): expected \($expected | tojson), got \($actual | tojson)")
  end;

def expect_label($name; $key; $value):
  "org.opencontainers.image.\($key)" as $field
  | expect("\($name).labels.\($field)"; .labels[$field]; $value);

# Bake prints exporter options as strings, including HCL booleans.
def disabled: tostring | test("^(0|f|false)$"; "i");

expect("group.oci.targets"; ((.group.oci.targets // []) | sort); ["oci-amd64", "oci-arm64"])
| ("amd64", "arm64") as $arch
| "oci-\($arch)" as $name
| .target[$name]
| if . == null then error("missing target \($name)") else . end
| expect("\($name).platforms"; .platforms; ["linux/\($arch)"])
| expect("\($name).output count"; (.output | length); 1)
| expect("\($name).output[0].type"; .output[0].type; "oci")
| expect("\($name).output[0].dest"; .output[0].dest; "\(env.OCI_OUTPUT_DIR)/\($arch).oci.tar")
| if (.output[0].tar | disabled) or (.output[0].archive | disabled)
  then error("\($name).output[0]: expected an OCI tar archive") else . end
# Some products strip the release tag's leading v for the binary.
| if .args.VERSION == env.VERSION then .
  else expect("\($name).args.VERSION"; .args.VERSION; (env.VERSION | ltrimstr("v")))
  end
| expect_label($name; "version"; env.OCI_VERSION)
| expect_label($name; "created"; env.BUILD_DATE)
| expect_label($name; "revision"; env.REVISION)
| if (.labels["org.opencontainers.image.source"] // "" | test("\\S")) then "\($name) OK"
  else error("\($name).labels.org.opencontainers.image.source: expected a nonempty source")
  end
