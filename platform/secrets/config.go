package secrets

type Config struct {
	KMSKeyID  string
	LocalKey  string
	AWSRegion string
}
