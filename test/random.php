// Keeps PHP's generators busy and writes what they give: see programs.sh.
$ticks = fopen("/tmp/ticks", "a");
$own = class_exists("Random\\Randomizer") ? new Random\Randomizer(new Random\Engine\Mt19937()) : null;
while (true) {
  for ($n = 0; $n < 20; $n++) {
    fwrite($ticks, sprintf("1.mt_rand %08x%08x%08x%08x\n", mt_rand(), mt_rand(), mt_rand(), mt_rand()));
    fwrite($ticks, "1.shuffle " . str_shuffle("abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH") . "\n");
    if ($own) fwrite($ticks, "1.own " . bin2hex($own->getBytes(16)) . "\n");
  }
  usleep(2000);
}
