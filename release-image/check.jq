def expect($field; $actual; $expected):
  if $actual == $expected then .
  else error("\($field): expected \($expected | tojson), got \($actual | tojson)")
  end;

def expect_label($name; $key; $value):
  "org.opencontainers.image.\($key)" as $field
  | expect("\($name).labels.\($field)"; .labels[$field]; $value);

# BuildKit uses Go's ParseBool. Only tar also accepts an empty string as true.
def expect_enabled($name; $key):
  .output[0][$key] as $value
  | if ($value | IN(null, "1", "t", "T", "true", "True", "TRUE")) or ($key == "tar" and $value == "")
    then .
    else error("\($name).output[0].\($key): expected true, got \($value | tojson)")
    end;

# Bake prints the groups selected by oci. Keep members that resolved to
# targets, excluding group references and targets used only as linked contexts.
.target as $targets
| [.group[].targets[]? | select($targets[.])] as $members
| expect("group.oci.targets"; ($members | unique); ["oci-amd64", "oci-arm64"])
| ("amd64", "arm64") as $arch
| "oci-\($arch)" as $name
| .target[$name]
| if (.call | IN(null, "", "build")) then .
  else error("\($name).call: expected build, got \(.call | tojson)") end
| expect("\($name).platforms"; .platforms; ["linux/\($arch)"])
| expect("\($name).output count"; (.output | length); 1)
| expect("\($name).output[0].type"; .output[0].type; "oci")
| expect("\($name).output[0].dest"; .output[0].dest; "\(env.OCI_OUTPUT_DIR)/\($arch).oci.tar")
| expect_enabled($name; "tar")
| expect_enabled($name; "oci-mediatypes")
| expect("\($name).args.VERSION"; .args.VERSION; $version)
| expect_label($name; "version"; env.OCI_VERSION)
| expect_label($name; "created"; env.BUILD_DATE)
| expect_label($name; "revision"; env.REVISION)
| if (.labels["org.opencontainers.image.source"] // "" | test("\\S")) then "\(env.VERSION) \($name) OK"
  else error("\($name).labels.org.opencontainers.image.source: expected a nonempty source")
  end
