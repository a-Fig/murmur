package scrub

// The lines of references_test.go (#1376), apart from its assertions: every value is made up, and
// none could be mistaken for a real key. A known key's format is written in pieces.

// referenceNames are names that say a value is a reference, by kind, and referenceValues the plain
// references each kind takes. Each is blocked on main, being 12 characters or more with letters
// and digits.
var (
	nameNames = []string{"SECRET_NAME", "secretName", "token_name", "DB_PASSWORD_NAME"}
	fileNames = []string{"TOKEN_FILE", "password_file", "secretPath", "API_KEY_PATH"}
	webNames  = []string{"tokenEndpoint", "TOKEN_URL", "client_secret_uri", "OAUTH_TOKEN_ENDPOINT"}
	envNames  = []string{"api_key_env", "SECRET_ENV", "dbPasswordEnv"}

	nameValues = []string{"grafana-tls-v2", "prod/db-creds-2024", "my-app-key-id-01", "db_creds_prod.v2"}
	fileValues = []string{"/var/run/secrets/token1", "/run/secrets/db-password-1", "./secrets/api-token-3", "~/.config/app/token2"}
	webValues  = []string{"/oauth2/v1/token", "/oauth2/v2.0/token", "/api/v1/oauth2/token"}
	envValues  = []string{"OPENAI_API_KEY_V2", "DATABASE_PASSWORD_2", "STRIPE_SECRET_KEY_PROD2"}
)

// randomValues look like credentials, in the shapes and lengths they come in: none is a plain
// reference, so each stays blocked under any name.
var randomValues = []string{
	"9f86d081884c7d659a2feaa0c55ad015", // hex, 32
	"a3f5c9e17b2d4068",                 // hex, 16
	"9f86d081884c7d659a2feaa0c55ad015a3f5c9e17b2d406891b0e8c4d7f62a15", // hex, 64
	"Zm9vYmFyMTIzNDU2Nzg5MA==",             // base64
	"qJ4+Zm9vYmFy/MTIzNDU2Nzg5MAbX7+c9w==", // base64 with + and /
	"Zm9v-YmFy_MTIz-NDU2Nw",                // base64url
	"3f2504e0-4f5b-11d9-9669-0800200c9a66", // UUID
	"3F2504E04F5B11D996690800200C9A66",     // UUID without dashes, capitals
	"qzxwvkjhgfdsapoiuytrewqlkjh7",         // letters and a digit
	"QZXWVKJHGFDSAPOIUYTREWQLKJH7",         // capitals and a digit
	"abcdefghijklmnopqrstuvwx1234",         // 24 letters and a number
	"ab12-cd34-ef56-gh78",                  // separators
	"Xk9m-Pq2L-vR7t-N4wZ",
	"xk_9m_pq_2l_vr_7t",
	"hunter2-hunter2",
	"correct-horse-battery-9staple",
	"Tr0ub4dor3xyz1", // passwords with words and digits
	"Sup3rS3cretPass!",
	"hunter2Hunter2X9",
	"P4ssw0rd-2024",
	"Xk9mPq2LvR7tN4wZ",
}

// assignments writes name and value as an assignment in the ways agents carry one: a .env line, a
// YAML line, either quoted, JSON, and JSON within JSON.
func assignments(name, value string) []string {
	return []string{
		name + "=" + value,
		name + ": " + value,
		name + `="` + value + `"`,
		name + `: '` + value + `'`,
		`{"` + name + `": "` + value + `"}`,
		`{"args": "{\"` + name + `\": \"` + value + `\"}"}`,
	}
}

// crossLines is assignments for every name with every value.
func crossLines(names, values []string) (lines []string) {
	for _, n := range names {
		for _, v := range values {
			lines = append(lines, assignments(n, v)...)
		}
	}
	return lines
}

// referencePassLines are the lines that were blocked on main and now pass.
func referencePassLines() []string {
	lines := []string{
		// The rows of the issue.
		"secretName: grafana-tls-v2",
		`tokenEndpoint: "/oauth2/v1/token"`,
		"SECRET_NAME=prod/db-creds-2024",
		"TOKEN_FILE=/var/run/secrets/token1",
		"password_file: /run/secrets/db-password-1",
		"api_key_env: OPENAI_API_KEY_V2",
		// In a sentence, and in a manifest.
		"set SECRET_NAME=prod/db-creds-2024 in the .env file",
		"  tls:\n    - secretName: grafana-tls-v2\n      hosts: [grafana.example.com]\n",
		`{"secretName": "grafana-tls-v2", "version": "v2"}`,
	}
	lines = append(lines, crossLines(nameNames, nameValues)...)
	lines = append(lines, crossLines(fileNames, fileValues)...)
	lines = append(lines, crossLines(webNames, webValues)...)
	return append(lines, crossLines(envNames, envValues)...)
}

// referenceBlockedLines stay blocked: a credential in a reference's place, of every shape in
// randomValues, and the same as the last part of a path.
func referenceBlockedLines() []string {
	var lines []string
	for _, names := range [][]string{nameNames, fileNames, webNames, envNames} {
		lines = append(lines, crossLines(names, randomValues)...)
	}
	for _, v := range randomValues {
		lines = append(lines, crossLines(fileNames, []string{"/tmp/" + v, "/var/run/secrets/" + v, "./" + v, "~/.config/" + v})...)
		lines = append(lines, crossLines(webNames, []string{"/oauth2/" + v, "/oauth2/v1/" + v, "/" + v})...)
		lines = append(lines, crossLines(nameNames, []string{"prod/" + v, "prod-" + v})...)
	}
	return append(lines, referenceBlockedOthers...)
}

// referenceBlockedOthers are blocked for a reason of their own.
var referenceBlockedOthers = []string{
	// Names ending in ID name a credential or an identity, and stay as they were.
	"accessKeyId: my-app-key-id-01", // a row of the issue: no rule for it is narrow enough
	"SECRET_ID=prod-db-creds-2024",
	"secret_id: 8f3a1c0e-5b7d-4e2a-9c41-6d0b7e3f2a19", // Vault's AppRole
	"TOKEN_ID=db-creds-2024-v2",
	"vault write auth/approle/login role_id=web secret_id=8f3a1c0e-5b7d-4e2a-9c41-6d0b7e3f2a19",
	// Not the shape of the kind the name says.
	"api_key_env: openai_api_key_v2", // an environment variable's name is capitals
	"TOKEN_ENV=SK_9F2A_77XQ_KLMNOP",
	"SECRET_NAME=Password1234", // no separator: a word and a number, not a name
	"TOKEN_FILE=/var/run/secrets2/token1",
	"TOKEN_FILE=/var/run/secrets2/token", // a number belongs to the last part only
	"SECRET_NAME=prod2/db-creds",
	"TOKEN_FILE=/var/run/token1/db-password-2",
	"tokenEndpoint: oauth2/v1/token", // a path from the root, or nothing
	"tokenEndpoint: /a1/b2/c3/token",
	"TOKEN_FILE=/etc/ssl/key-2.pem",
	// A known key's format is found whatever the name.
	"SECRET_NAME=sk-ant-" + "api03-abcdefghijklmnopqrstuvwxyz",
	"TOKEN_FILE=/tmp/ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB",
	"api_key_env=AKIA" + "IOSFODNN7EXAMPLE",
	`{"tokenEndpoint": "/hooks/` + "xoxb-" + `1234567890-abcdefghij"}`,
	// The reference is fine, what comes with it isn't.
	`SECRET_NAME="prod-db-2024 Xk9mPq2LvR7tN4wZ"`,
	`SECRET_NAME="prod-db-2024 purple monkey 42 dishwasher"`, // the whole quoted value is the reference, or none of it
	"SECRET_NAME=prod-db-2024 Xk9mPq2LvR7tN4wZ",
	`secretName: grafana-tls-v2 "Xk9mPq2LvR7tN4wZ"`,
	`{"secretName": "grafana-tls-v2", "note": "Xk9mPq2LvR7tN4wZ"}`,
	`{"args": "{\"secretName\": \"grafana-tls-v2\", \"note\": \"Xk9mPq2LvR7tN4wZ\"}"}`,
	"TOKEN_FILE=/run/secrets/token1 API_KEY=Xk9mPq2LvR7tN4wZ",
	"SECRET_NAME=prod-db-2024 PASSWORD=Sup3rS3cretPass!",
	"SECRET_NAME=prod-db-2024\nDB_PASSWORD=Sup3rS3cretPass!\n",
	"TOKEN_FILE=/run/secrets/token1 and /var/log/app-2024-server.log", // a long name after it: when in doubt
	"password_file: /run/secrets/db-password-1 # Tr0ub4dor3xyz1",
	"https://bob:" + "pa1ss2word3" + "@db.example.com/ SECRET_NAME=prod-db-2024",
}

// referenceUnchanged pass on main too, having no digit for looksSecret to see; this change leaves
// them as they were.
var referenceUnchanged = []string{
	"SECRET_NAME=qzxwvkjhgfdsapoiuytrewqlkjh",
	"api_key_env=QZXWVKJHGFDSAPOIUYTREWQLKJH",
	"tokenUrl: https://login.example.com/oauth2/v2.0/token",
	"max_tokens: 4096",
	"TOKEN_FILE=/tmp/qzxwvkjhgfdsapoiuytrewqlkjh",
}
