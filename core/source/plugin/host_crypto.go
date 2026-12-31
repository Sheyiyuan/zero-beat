package plugin

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"

	"github.com/dop251/goja"
)

func decodeBytes(data, encoding string) ([]byte, error) {
	switch strings.ToLower(encoding) {
	case "", "utf8", "utf-8", "raw":
		return []byte(data), nil
	case "base64":
		return base64.StdEncoding.DecodeString(data)
	case "hex":
		return hex.DecodeString(data)
	default:
		return nil, fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func encodeBytes(data []byte, encoding string) (string, error) {
	switch strings.ToLower(encoding) {
	case "utf8", "utf-8", "raw":
		return string(data), nil
	case "base64":
		return base64.StdEncoding.EncodeToString(data), nil
	case "hex":
		return hex.EncodeToString(data), nil
	default:
		return "", fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func (v *machine) cryptoAPI() map[string]any {
	output := func(data []byte, encoding string) goja.Value {
		s, err := encodeBytes(data, encoding)
		v.check(err)
		return v.rt.ToValue(s)
	}
	digest := func(newHash func() hash.Hash) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			h := newHash()
			h.Write([]byte(c.Argument(0).String()))
			return output(h.Sum(nil), optionalString(c, 1, "hex"))
		}
	}
	crypt := func(decrypt bool) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			var o aesOptions
			v.decode(c.Argument(0), &o)
			result, err := o.crypt(decrypt)
			v.check(err)
			return v.rt.ToValue(result)
		}
	}
	return map[string]any{
		"md5": digest(md5.New), "sha1": digest(sha1.New), "sha256": digest(sha256.New),
		"hmacSha256": func(c goja.FunctionCall) goja.Value {
			h := hmac.New(sha256.New, []byte(c.Argument(0).String()))
			h.Write([]byte(c.Argument(1).String()))
			return output(h.Sum(nil), optionalString(c, 2, "hex"))
		},
		"aesEncrypt": crypt(false), "aesDecrypt": crypt(true),
		"rsaEncryptRaw": func(data, modulus, exponent string) string {
			result, err := rsaEncryptRaw(data, modulus, exponent)
			v.check(err)
			return result
		},
		"randomBytes": func(c goja.FunctionCall) goja.Value {
			n := c.Argument(0).ToInteger()
			if n < 0 || n > 4096 {
				panic(v.rt.NewTypeError("randomBytes length must be 0..4096"))
			}
			b := make([]byte, n)
			_, err := rand.Read(b)
			v.check(err)
			return output(b, optionalString(c, 1, "hex"))
		},
		"base64Encode":    func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) },
		"base64Decode":    func(s string) string { b, err := base64.StdEncoding.DecodeString(s); v.check(err); return string(b) },
		"base64URLEncode": func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) },
		"hexEncode":       func(s string) string { return hex.EncodeToString([]byte(s)) },
		"hexDecode":       func(s string) string { b, err := hex.DecodeString(s); v.check(err); return string(b) },
	}
}

type aesOptions struct {
	Alg, Key, IV, Data                                 string
	KeyEncoding, IVEncoding, DataEncoding, OutEncoding string
	Padding                                            string
}

func (o aesOptions) crypt(decrypt bool) (string, error) {
	alg := strings.ToLower(o.Alg)
	keyLen := 16
	switch alg {
	case "aes-128-cbc", "aes-128-ecb":
	case "aes-256-cbc":
		keyLen = 32
	default:
		return "", fmt.Errorf("unsupported AES algorithm %q", alg)
	}
	key, err := decodeBytes(o.Key, o.KeyEncoding)
	if err != nil {
		return "", err
	}
	if len(key) != keyLen {
		return "", fmt.Errorf("%s requires a %d-byte key", alg, keyLen)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	if decrypt && o.DataEncoding == "" {
		o.DataEncoding = "base64"
	}
	if o.OutEncoding == "" {
		o.OutEncoding = "base64"
		if decrypt {
			o.OutEncoding = "utf8"
		}
	}
	data, err := decodeBytes(o.Data, o.DataEncoding)
	if err != nil {
		return "", err
	}
	const size = aes.BlockSize
	pad := strings.ToLower(o.Padding)
	if pad != "" && pad != "pkcs7" && pad != "none" {
		return "", errors.New("unsupported AES padding")
	}
	if !decrypt && pad != "none" {
		n := size - len(data)%size
		data = append(data, bytes.Repeat([]byte{byte(n)}, n)...)
	}
	if len(data)%size != 0 {
		return "", errors.New("AES input must contain whole blocks")
	}
	if alg == "aes-128-ecb" {
		transform := block.Encrypt
		if decrypt {
			transform = block.Decrypt
		}
		for i := 0; i < len(data); i += size {
			transform(data[i:], data[i:])
		}
	} else {
		iv, err := decodeBytes(o.IV, o.IVEncoding)
		if err != nil {
			return "", err
		}
		if len(iv) != size {
			return "", errors.New("AES-CBC requires a 16-byte IV")
		}
		if decrypt {
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
		} else {
			cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		}
	}
	if decrypt && pad != "none" {
		if len(data) == 0 {
			return "", errors.New("empty AES ciphertext")
		}
		n := int(data[len(data)-1])
		if n == 0 || n > size || !bytes.Equal(data[len(data)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
			return "", errors.New("invalid PKCS#7 padding")
		}
		data = data[:len(data)-n]
	}
	return encodeBytes(data, o.OutEncoding)
}

// Raw public operation for legacy protocols. Bound the native work since a
// VM interrupt cannot preempt math/big. Data is the literal input byte string.
func rsaEncryptRaw(data, modulus, exponent string) (string, error) {
	if len(modulus) > 4096 || len(exponent) > 16 || len(data) > 2048 {
		return "", errors.New("RSA input too large")
	}
	n, ok := new(big.Int).SetString(modulus, 16)
	if !ok || n.Sign() <= 0 {
		return "", errors.New("invalid RSA modulus")
	}
	e, ok := new(big.Int).SetString(exponent, 16)
	if !ok || e.Sign() <= 0 {
		return "", errors.New("invalid RSA exponent")
	}
	m := new(big.Int).SetBytes([]byte(data))
	encrypted := new(big.Int).Exp(m, e, n)
	return hex.EncodeToString(encrypted.FillBytes(make([]byte, (n.BitLen()+7)/8))), nil
}
