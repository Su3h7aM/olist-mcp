// Command keyring seals and opens a fictional value for the restore drill.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/Su3h7aM/olist-mcp/internal/keyring"
)

const account, field, fixture = "drill-account", "refresh_token", "fictional-drill-token"

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: keyring seal|open key-file")
	}
	keys, err := os.ReadFile(os.Args[2])
	require(err)
	ring, err := keyring.Parse(string(keys))
	require(err)
	switch os.Args[1] {
	case "seal":
		sealed, err := ring.Seal(account, field, []byte(fixture))
		require(err)
		data, err := json.Marshal(sealed)
		require(err)
		fmt.Println(base64.StdEncoding.EncodeToString(data))
	case "open":
		var sealed keyring.Sealed
		require(json.NewDecoder(base64.NewDecoder(base64.StdEncoding, os.Stdin)).Decode(&sealed))
		plain, err := ring.Open(account, field, sealed)
		require(err)
		if string(plain) != fixture {
			log.Fatal("restored value differs from fixture")
		}
	default:
		log.Fatal("expected seal or open")
	}
}

func require(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
