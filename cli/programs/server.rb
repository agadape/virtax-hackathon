# Answers each request with a new value from every generator of Ruby's.
require "json"
require "openssl"
require "securerandom"
require "socket"
own = Random.new
make = {
  "SecureRandom.hex" => -> { SecureRandom.hex(16) },
  "SecureRandom.uuid" => -> { SecureRandom.uuid },
  "OpenSSL::Random" => -> { OpenSSL::Random.random_bytes(16).unpack1("H*") },
  "rand" => -> { rand(2**64).to_s(16) },
  "Random.new" => -> { own.rand(2**64).to_s(16) },
}
server = TCPServer.new("127.0.0.1", 8080)
loop do
  asked = server.accept
  asked.readpartial(4096)
  body = JSON.generate(make.transform_values(&:call))
  asked.write("HTTP/1.0 200 OK\r\ncontent-length: #{body.bytesize}\r\n\r\n#{body}")
  asked.close
end
