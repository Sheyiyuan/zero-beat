package plugin

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"testing"
)

func TestCryptoVectors(t *testing.T) {
	p := testPool(t, `
 const c=host.crypto;
 exports.manifest={id:"crypto"};
 exports.vectors=()=>{
   const opts={alg:"aes-128-cbc",key:"0123456789abcdef",iv:"abcdef9876543210",data:"abc"};
   const encrypted=c.aesEncrypt(opts);
   const ecb={alg:"aes-128-ecb",key:"30313233343536373839616263646566",keyEncoding:"hex",
              data:"0123456789abcdef",padding:"none",outEncoding:"hex"};
   const big={...opts,alg:"aes-256-cbc",key:opts.key+opts.key};
   return {
     md5:c.md5("abc"),sha1:c.sha1("abc"),sha256:c.sha256("abc","base64"),
     mac:c.hmacSha256("key","abc"),cbc:encrypted,plain:c.aesDecrypt({...opts,data:encrypted}),
     ecb:c.aesEncrypt(ecb),ecbPlain:c.aesDecrypt({...ecb,data:c.aesEncrypt(ecb),dataEncoding:"hex",outEncoding:"utf8"}),
     big:c.aesDecrypt({...big,data:c.aesEncrypt(big)}),
     rsa:c.rsaEncryptRaw("A","010001","03"),
     random:String(c.randomBytes(4096).length),b64:c.base64Decode(c.base64Encode("abc")),
     hex:c.hexDecode(c.hexEncode("abc")),url:c.base64URLEncode("a?")
   };
 };
 exports.random=n=>c.randomBytes(n);
 exports.decrypt=data=>c.aesDecrypt({alg:"aes-128-ecb",key:"0123456789abcdef",data});
 `, ManagerOptions{})
	got, err := invoke[map[string]string](t.Context(), p, "vectors")
	if err != nil {
		t.Fatal(err)
	}
	input := []byte("abc")
	mac := hmac.New(sha256.New, []byte("key"))
	mac.Write(input)
	sha := sha256.Sum256(input)
	key := []byte("0123456789abcdef")
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	ecb := make([]byte, 16)
	block.Encrypt(ecb, key)
	cbc := append([]byte("abc"), bytes.Repeat([]byte{13}, 13)...)
	cipher.NewCBCEncrypter(block, []byte("abcdef9876543210")).CryptBlocks(cbc, cbc)
	encrypted := new(big.Int).Exp(big.NewInt('A'), big.NewInt(3), big.NewInt(65537))
	want := map[string]string{
		"md5": fmt.Sprintf("%x", md5.Sum(input)), "sha1": fmt.Sprintf("%x", sha1.Sum(input)),
		"sha256": base64.StdEncoding.EncodeToString(sha[:]), "mac": hex.EncodeToString(mac.Sum(nil)),
		"cbc": base64.StdEncoding.EncodeToString(cbc), "ecb": hex.EncodeToString(ecb),
		"plain": "abc", "ecbPlain": string(key), "big": "abc", "rsa": fmt.Sprintf("%06x", encrypted),
		"random": "8192", "b64": "abc", "hex": "abc", "url": base64.RawURLEncoding.EncodeToString([]byte("a?")),
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
	if _, err = p.call(t.Context(), "random", 4097); err == nil {
		t.Error("randomBytes accepted >4096")
	}
	if _, err = p.call(t.Context(), "decrypt", "YWJj"); err == nil {
		t.Error("accepted truncated AES block")
	}
}
