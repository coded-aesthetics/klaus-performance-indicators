package browser

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
	"golang.org/x/crypto/pbkdf2"
)

const (
	braveCookieDB   = "Library/Application Support/BraveSoftware/Brave-Browser/Default/Cookies"
	keychainService = "Brave Safe Storage"
	pbkdf2Salt      = "saltysalt"
	pbkdf2Iter      = 1003
	pbkdf2KeyLen    = 16
)

func ReadClaudeCookies() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	dbPath := filepath.Join(home, braveCookieDB)
	tmpPath, err := copyToTemp(dbPath)
	if err != nil {
		return "", fmt.Errorf("copy cookie db: %w", err)
	}
	defer os.Remove(tmpPath)

	key, err := decryptionKey()
	if err != nil {
		return "", fmt.Errorf("keychain: %w", err)
	}

	db, err := sql.Open("sqlite", tmpPath+"?mode=ro")
	if err != nil {
		return "", fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	rows, err := db.Query(
		`SELECT name, encrypted_value FROM cookies WHERE host_key IN ('.claude.ai', 'claude.ai') AND encrypted_value IS NOT NULL`,
	)
	if err != nil {
		return "", fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var parts []string
	for rows.Next() {
		var name string
		var encVal []byte
		if err := rows.Scan(&name, &encVal); err != nil {
			continue
		}
		val, err := decryptCookieValue(encVal, key)
		if err != nil || val == "" {
			continue
		}
		if !isValidCookieValue(val) {
			continue
		}
		parts = append(parts, name+"="+val)
	}

	if len(parts) == 0 {
		return "", fmt.Errorf("no claude.ai cookies found in Brave")
	}
	return strings.Join(parts, "; "), nil
}

func copyToTemp(src string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()

	tmp, err := os.CreateTemp("", "klaus-cookies-*.db")
	if err != nil {
		return "", err
	}
	defer tmp.Close()

	if _, err := io.Copy(tmp, in); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

func decryptionKey() ([]byte, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-w").Output()
	if err != nil {
		return nil, fmt.Errorf("could not read Brave Safe Storage from Keychain: %w", err)
	}
	password := strings.TrimSpace(string(out))
	return pbkdf2.Key([]byte(password), []byte(pbkdf2Salt), pbkdf2Iter, pbkdf2KeyLen, sha1.New), nil
}

func isValidCookieValue(s string) bool {
	for _, b := range []byte(s) {
		if b < 0x20 || b == 0x7f {
			return false
		}
	}
	return true
}

func decryptCookieValue(encrypted []byte, key []byte) (string, error) {
	if len(encrypted) <= 3 {
		return string(encrypted), nil
	}
	if string(encrypted[:3]) != "v10" {
		return string(encrypted), nil
	}
	encrypted = encrypted[3:]

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	if len(encrypted) < aes.BlockSize || len(encrypted)%aes.BlockSize != 0 {
		return "", fmt.Errorf("ciphertext too short or misaligned")
	}

	iv := make([]byte, aes.BlockSize)
	for i := range iv {
		iv[i] = 0x20
	}

	mode := cipher.NewCBCDecrypter(block, iv)
	plaintext := make([]byte, len(encrypted))
	mode.CryptBlocks(plaintext, encrypted)

	// PKCS7 unpad
	if len(plaintext) == 0 {
		return "", nil
	}
	padLen := int(plaintext[len(plaintext)-1])
	if padLen > aes.BlockSize || padLen > len(plaintext) || padLen == 0 {
		return "", fmt.Errorf("invalid padding")
	}
	plaintext = plaintext[:len(plaintext)-padLen]

	// Newer Chromium prepends a 32-byte HMAC signature to the plaintext
	const hmacLen = 32
	if len(plaintext) > hmacLen {
		plaintext = plaintext[hmacLen:]
	}

	return string(plaintext), nil
}
