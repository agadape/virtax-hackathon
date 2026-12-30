// Keeps PHP's generators busy and writes what they give: see programs.sh.
$ticks = fopen("/tmp/ticks", "a");
$own = class_exists("Random\\Randomizer") ? new Random\Randomizer(new Random\Engine\Mt19937()) : null;
for ($tick = 0; ; $tick++) {
  fwrite($ticks, sprintf("php.begins %d %d\n", microtime(true) * 1000, $tick));
  for ($n = 0; $n < 20; $n++) {
    fwrite($ticks, sprintf("php.mt_rand %08x%08x%08x%08x $tick\n", mt_rand(), mt_rand(), mt_rand(), mt_rand()));
    fwrite($ticks, sprintf("php.lcg_value %.9f%.9f%.9f $tick\n", lcg_value(), lcg_value(), lcg_value()));
    fwrite($ticks, "php.shuffle " . str_shuffle("abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH") . " $tick\n");
    if ($own) fwrite($ticks, "php.own " . bin2hex($own->getBytes(16)) . " $tick\n");
  }
  usleep(2000);
}
