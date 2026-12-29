// Answers each request with a new value from every generator of PHP's.
$own = new Random\Randomizer(new Random\Engine\Mt19937());
$make = [
  "random_bytes" => fn() => bin2hex(random_bytes(16)),
  "Randomizer" => fn() => bin2hex((new Random\Randomizer())->getBytes(16)),
  "mt_rand" => fn() => sprintf("%08x%08x", mt_rand(), mt_rand()),
  "Mt19937" => fn() => bin2hex($own->getBytes(16)),
  "lcg_value" => fn() => (string) lcg_value(),
];
$server = stream_socket_server("tcp://127.0.0.1:8080");
while (true) {
  if (!$asked = @stream_socket_accept($server, -1)) continue;
  fread($asked, 4096);
  $body = json_encode(array_map(fn($one) => $one(), $make));
  fwrite($asked, "HTTP/1.0 200 OK\r\ncontent-length: " . strlen($body) . "\r\n\r\n" . $body);
  fclose($asked);
}
