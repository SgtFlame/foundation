storage "file" {
  path = "/opt/vault/data"
}
listener "tcp" {
  address     = "VAULT"
  tls_disable = true
}
