package docker

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"

	"github.com/opencontainers/go-digest"
	"github.com/sirupsen/logrus"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/image/v5/internal/rootless"
	"go.podman.io/image/v5/types"
	"go.podman.io/storage/pkg/configfile"
	"go.podman.io/storage/pkg/homedir"
	"go.podman.io/storage/pkg/unshare"
	"go.yaml.in/yaml/v4"
)

// defaultUserDockerDir is the default lookaside directory for unprivileged user
var defaultUserDockerDir = filepath.FromSlash(".local/share/containers/sigstore")

// defaultDockerDir is the default lookaside directory for root
var defaultDockerDir = "/var/lib/containers/sigstore"

// registryConfiguration is one of the files configuring lookaside locations, or the result of merging them all.
// NOTE: Keep this in sync with docs/registries.d.md!
type registryConfiguration struct {
	DefaultDocker *registryNamespace `yaml:"default-docker"`
	// The key is a namespace, using fully-expanded Docker reference format or parent namespaces (per dockerReference.PolicyConfiguration*),
	Docker map[string]registryNamespace `yaml:"docker"`
}

// registryNamespace defines lookaside locations for a single namespace.
type registryNamespace struct {
	Lookaside              string `yaml:"lookaside"`         // For reading, and if LookasideStaging is not present, for writing.
	LookasideStaging       string `yaml:"lookaside-staging"` // For writing only.
	SigStore               string `yaml:"sigstore"`          // For compatibility, deprecated in favor of Lookaside.
	SigStoreStaging        string `yaml:"sigstore-staging"`  // For compatibility, deprecated in favor of LookasideStaging.
	UseSigstoreAttachments *bool  `yaml:"use-sigstore-attachments,omitempty"`
	SHA256Only             *bool  `yaml:"sha256-only,omitempty"`
}

// lookasideStorageBase is an "opaque" type representing a lookaside Docker signature storage.
// Users outside of this file should use SignatureStorageBaseURL and lookasideStorageURL below.
type lookasideStorageBase *url.URL

// SignatureStorageBaseURL reads configuration to find an appropriate lookaside storage URL for ref, for write access if “write”.
// the usage of the BaseURL is defined under docker/distribution registries—separate storage of docs/signature-protocols.md
// Warning: This function only exposes configuration in registries.d;
// just because this function returns an URL does not mean that the URL will be used by c/image/docker (e.g. if the registry natively supports X-R-S-S).
func SignatureStorageBaseURL(sys *types.SystemContext, ref types.ImageReference, write bool) (*url.URL, error) {
	dr, ok := ref.(dockerReference)
	if !ok {
		return nil, errors.New("ref must be a dockerReference")
	}
	config, err := loadRegistryConfiguration(sys)
	if err != nil {
		return nil, err
	}

	return config.lookasideStorageBaseURL(dr, write)
}

// loadRegistryConfiguration returns a registryConfiguration appropriate for sys.
func loadRegistryConfiguration(sys *types.SystemContext) (*registryConfiguration, error) {
	registriesFiles := configfile.File{
		Name:                           "registries",
		Extension:                      "yaml",
		DoNotLoadMainFiles:             true,
		DoNotUseExtensionForConfigName: true,
		UserId:                         unshare.GetRootlessUID(),
		ErrorIfNotFound:                false,
	}
	if sys != nil {
		registriesFiles.RootForImplicitAbsolutePaths = sys.RootForImplicitAbsolutePaths
		if sys.RegistriesDirPath != "" {
			registriesFiles.CustomConfigFileDropInDirectory = sys.RegistriesDirPath
			logrus.Debugf(`Using registries.d directory %s`, registriesFiles.CustomConfigFileDropInDirectory)
		}
	}
	mergedConfig := registryConfiguration{Docker: map[string]registryNamespace{}}
	dockerDefaultMergedFrom := ""
	nsMergedFrom := map[string]string{}
	for item, err := range configfile.Read(&registriesFiles) {
		if err != nil {
			return nil, err
		}
		contents, err := io.ReadAll(item.Reader)
		if err != nil {
			return nil, err
		}
		logrus.Debugf(`Reading registries signature storage configuration from %q`, item.Name)
		var config registryConfiguration
		if err := yaml.Load(contents, &config); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", item.Name, err)
		}

		if config.DefaultDocker != nil {
			if mergedConfig.DefaultDocker != nil {
				return nil, fmt.Errorf(`Error parsing signature storage configuration: "default-docker" defined both in %q and %q`,
					dockerDefaultMergedFrom, item.Name)
			}
			mergedConfig.DefaultDocker = config.DefaultDocker
			dockerDefaultMergedFrom = item.Name
		}

		for nsName, nsConfig := range config.Docker {
			if _, ok := mergedConfig.Docker[nsName]; ok {
				return nil, fmt.Errorf(`Error parsing signature storage configuration: "docker" namespace %q defined both in %q and %q`,
					nsName, nsMergedFrom[nsName], item.Name)
			}
			mergedConfig.Docker[nsName] = nsConfig
			nsMergedFrom[nsName] = item.Name
		}
	}
	return &mergedConfig, nil
}

// lookasideStorageBaseURL returns an appropriate signature storage URL for ref, for write access if “write”.
// the usage of the BaseURL is defined under docker/distribution registries—separate storage of docs/signature-protocols.md
func (config *registryConfiguration) lookasideStorageBaseURL(dr dockerReference, write bool) (*url.URL, error) {
	topLevel := config.signatureTopLevel(dr, write)
	var baseURL *url.URL
	if topLevel != "" {
		u, err := url.Parse(topLevel)
		if err != nil {
			return nil, fmt.Errorf("Invalid signature storage URL %s: %w", topLevel, err)
		}
		baseURL = u
	} else {
		// returns default directory if no lookaside specified in configuration file
		baseURL = builtinDefaultLookasideStorageDir(rootless.GetRootlessEUID())
		logrus.Debugf(" No signature storage configuration found for %s, using built-in default %s", dr.PolicyConfigurationIdentity(), baseURL.Redacted())
	}
	// NOTE: Keep this in sync with docs/signature-protocols.md!
	// FIXME? Restrict to explicitly supported schemes?
	repo := reference.Path(dr.ref) // Note that this is without a tag or digest.
	if path.Clean(repo) != repo {  // Coverage: This should not be reachable because /./ and /../ components are not valid in docker references
		return nil, fmt.Errorf("Unexpected path elements in Docker reference %s for signature storage", dr.ref.String())
	}
	baseURL.Path = baseURL.Path + "/" + repo
	return baseURL, nil
}

// builtinDefaultLookasideStorageDir returns default signature storage URL as per euid
func builtinDefaultLookasideStorageDir(euid int) *url.URL {
	if euid != 0 {
		return &url.URL{Scheme: "file", Path: filepath.Join(homedir.Get(), defaultUserDockerDir)}
	}
	return &url.URL{Scheme: "file", Path: defaultDockerDir}
}

// findConfigSetting uses getSetting to find the setting (with settingDescription for debug logs)
// in the right scope for ref.
// Returns (true, value) if found, (false, _) otherwise.
//
// getSetting is called with a namespace configuration and should likewise return
// (true, value) if a setting was found in the namespace, and (false, _) otherwise.
func findConfigSetting[T any](config *registryConfiguration, ref dockerReference, settingDescription string, getSetting func(ns registryNamespace) (bool, T)) (bool, T) {
	// This should be a method on config after we update to Go 1.27.
	if config.Docker != nil {
		// Look for a full match.
		identity := ref.PolicyConfigurationIdentity()
		if ns, ok := config.Docker[identity]; ok {
			logrus.Debugf(` %s: using "docker" namespace %s`, settingDescription, identity)
			if found, res := getSetting(ns); found {
				return true, res
			}
		}

		// Look for a match of the possible parent namespaces.
		for _, name := range ref.PolicyConfigurationNamespaces() {
			if ns, ok := config.Docker[name]; ok {
				logrus.Debugf(` %s: using "docker" namespace %s`, settingDescription, name)
				if found, res := getSetting(ns); found {
					return true, res
				}
			}
		}
	}
	// Look for a default setting
	if config.DefaultDocker != nil {
		logrus.Debugf(` %s: using "default-docker" configuration`, settingDescription)
		if found, res := getSetting(*config.DefaultDocker); found {
			return true, res
		}
	}
	var zeroValue T
	return false, zeroValue
}

// config.signatureTopLevel returns an URL string configured in config for ref, for write access if “write”.
// (the top level of the storage, namespaced by repo.FullName etc.), or "" if nothing has been configured.
func (config *registryConfiguration) signatureTopLevel(ref dockerReference, write bool) string {
	if found, ret := findConfigSetting(config, ref, "Lookaside configuration", func(ns registryNamespace) (bool, string) {
		return ns.signatureTopLevel(write)
	}); found {
		return ret
	}
	return ""
}

// config.useSigstoreAttachments returns whether we should look for and write sigstore attachments.
// for ref.
func (config *registryConfiguration) useSigstoreAttachments(ref dockerReference) bool {
	if found, ret := findConfigSetting(config, ref, "Sigstore attachments", func(ns registryNamespace) (bool, bool) {
		if ns.UseSigstoreAttachments != nil {
			return true, *ns.UseSigstoreAttachments
		}
		return false, false
	}); found {
		return ret
	}
	return false
}

// config.sha256Only returns whether we should only write to the registry using SHA-256 digests
// for ref.
//
// This is necessary because on blob upload, we can’t reliably detect a registry which silently
// ignores the digest-algorithm query parameter; without this, users would need to manually
// request a conversion to SHA-256 for every push of a non-SHA-256 image.
func (config *registryConfiguration) sha256Only(ref dockerReference) bool {
	if found, ret := findConfigSetting(config, ref, "SHA-256 only", func(ns registryNamespace) (bool, bool) {
		if ns.SHA256Only != nil {
			return true, *ns.SHA256Only
		}
		return false, false
	}); found {
		return ret
	}
	return false
}

// ns.signatureTopLevel returns (true, an URL string configured in ns for ref), for write access if “write”.
// or (false, _) if nothing has been configured.
func (ns registryNamespace) signatureTopLevel(write bool) (bool, string) {
	if write {
		if ns.LookasideStaging != "" {
			logrus.Debugf(`  Using "lookaside-staging" %s`, ns.LookasideStaging)
			return true, ns.LookasideStaging
		}
		if ns.SigStoreStaging != "" {
			logrus.Debugf(`  Using "sigstore-staging" %s`, ns.SigStoreStaging)
			return true, ns.SigStoreStaging
		}
	}
	if ns.Lookaside != "" {
		logrus.Debugf(`  Using "lookaside" %s`, ns.Lookaside)
		return true, ns.Lookaside
	}
	if ns.SigStore != "" {
		logrus.Debugf(`  Using "sigstore" %s`, ns.SigStore)
		return true, ns.SigStore
	}
	return false, ""
}

// lookasideStorageURL returns an URL usable for accessing signature index in base with known manifestDigest.
// base is not nil from the caller
// NOTE: Keep this in sync with docs/signature-protocols.md!
func lookasideStorageURL(base lookasideStorageBase, manifestDigest digest.Digest, index int) (*url.URL, error) {
	if err := manifestDigest.Validate(); err != nil { // digest.Digest.Encoded() panics on failure, and could possibly result in a path with ../, so validate explicitly.
		return nil, err
	}
	sigURL := *base
	sigURL.Path = fmt.Sprintf("%s@%s=%s/signature-%d", sigURL.Path, manifestDigest.Algorithm(), manifestDigest.Encoded(), index+1)
	return &sigURL, nil
}
