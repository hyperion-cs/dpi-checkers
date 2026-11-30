package version

const defVersion = "v0.0.0"

var (
	Value          = defVersion
	containerBuild = "false"
)

func Container() bool {
	return containerBuild == "true"
}
