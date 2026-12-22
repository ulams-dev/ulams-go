package tenancy

import (
	"encoding/json"
	"fmt"
)

// redacted is what every serialisation path shows in place of the secret,
// the PHP StorageCredentials' __debugInfo value.
const redacted = "[redacted]"

// StorageCredentials is an S3 access key pair, the Go counterpart of the PHP
// Ulams\Tenancy\Storage\StorageCredentials. The secret never leaves this
// object by accident: printing the value, formatting it with %#v and encoding
// it as JSON all show the access key only, the way the PHP class's
// __toString, __debugInfo and jsonSerialize do.
type StorageCredentials struct {
	// AccessKey is the public half of the pair.
	AccessKey string

	// secret is the private half. Only Secret reveals it.
	secret string
}

// NewStorageCredentials returns the credentials for the given key pair.
func NewStorageCredentials(accessKey, secretKey string) StorageCredentials {
	return StorageCredentials{AccessKey: accessKey, secret: secretKey}
}

// Secret is the one place the secret is read: when it is written to the
// encrypted tenant record or an env file, the PHP StorageCredentials::secret.
func (c StorageCredentials) Secret() string {
	return c.secret
}

// String renders the credentials without the secret, the PHP __toString:
// "storage credentials for <access key>". fmt's %v goes through it, so
// printing a StorageCredentials never reveals the secret.
func (c StorageCredentials) String() string {
	return "storage credentials for " + c.AccessKey
}

// GoString renders the credentials for %#v with the secret redacted, the PHP
// __debugInfo that var_export and var_dump show.
func (c StorageCredentials) GoString() string {
	return fmt.Sprintf("tenancy.StorageCredentials{AccessKey: %q, secretKey: %q}", c.AccessKey, redacted)
}

// MarshalJSON encodes the credentials as {"accessKey": ..., "secretKey":
// "[redacted]"}, the PHP jsonSerialize.
func (c StorageCredentials) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		AccessKey string `json:"accessKey"`
		SecretKey string `json:"secretKey"`
	}{AccessKey: c.AccessKey, SecretKey: redacted})
}