# Keeps the PHP that is a part of Apache busy, with a page that never ends.
cat >/var/www/html/index.php <<'PHP'
<?php
set_time_limit(0);
$ticks = fopen("/tmp/ticks", "a");
for ($tick = 0; ; $tick++) {
  fwrite($ticks, sprintf("php.begins %d %d\n", microtime(true) * 1000, $tick));
  for ($n = 0; $n < 20; $n++) {
    fwrite($ticks, sprintf("php.mt_rand %08x%08x%08x%08x $tick\n", mt_rand(), mt_rand(), mt_rand(), mt_rand()));
    fwrite($ticks, sprintf("php.lcg_value %.9f%.9f%.9f $tick\n", lcg_value(), lcg_value(), lcg_value()));
    fwrite($ticks, "php.uniqid " . uniqid("", true) . " $tick\n");
  }
  usleep(2000);
}
PHP
apache2-foreground >/dev/null 2>&1 &
sleep 2
exec curl -s http://127.0.0.1/
