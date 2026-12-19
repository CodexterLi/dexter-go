// Command jwtkey generates an Ed25519 key for signing tokens.
//
// Run it from services/api:
//
//	go run ./cmd/jwtkey                  print a new private key (PEM) to stdout
//	go run ./cmd/jwtkey -out jwt.pem     write it to a file (mode 0600), refusing to overwrite
//
// The matching public key, key ID and the single-line form of the private key
// (for JWT_PRIVATE_KEY) go to stderr, so stdout stays a clean PEM.
package main

import (
	"encoding/base64"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"os"

	pkgjwt "dexter/pkg/auth/jwt"
)

func main() {
	out := flag.String("out", "", "file to write the private key to (default: stdout)")
	oneLine := flag.Bool("one-line", false, "also print the single-line form of the private key to stderr")
	flag.Parse()

	if err := run(*out, *oneLine); err != nil {
		log.Fatalf("jwtkey: %v", err)
	}
}

func run(out string, oneLine bool) error {
	keyPEM, err := pkgjwt.GeneratePrivateKeyPEM()
	if err != nil {
		return err
	}
	key, err := pkgjwt.ParsePrivateKey(string(keyPEM))
	if err != nil {
		return err
	}
	public := pkgjwt.NewSigner(key).PublicKey()
	publicPEM, err := pkgjwt.MarshalPublicKeyPEM(public)
	if err != nil {
		return err
	}

	if out == "" {
		if _, err := os.Stdout.Write(keyPEM); err != nil {
			return err
		}
	} else {
		// O_EXCL: never overwrite a key that may be in use.
		file, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("create %s: %w", out, err)
		}
		if _, err := file.Write(keyPEM); err != nil {
			_ = file.Close()
			return fmt.Errorf("write %s: %w", out, err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("close %s: %w", out, err)
		}
		fmt.Fprintf(os.Stderr, "private key written to %s\n", out)
	}

	fmt.Fprintf(os.Stderr, "key ID: %s\npublic key (give this to services that only verify):\n%s", pkgjwt.KeyID(public), publicPEM)
	if oneLine {
		block, _ := pem.Decode(keyPEM)
		fmt.Fprintf(os.Stderr, "private key on one line (for JWT_PRIVATE_KEY):\n%s\n", base64.StdEncoding.EncodeToString(block.Bytes))
	}
	return nil
}
