# Keeps Ruby's generators busy and writes what they give: see programs.sh.
ticks = File.open("/tmp/ticks", "a")
ticks.sync = true
own = Random.new
second = Random.new
loop do
  20.times do
    ticks.puts "1.rand #{rand(2**128).to_s(16)}"
    ticks.puts "1.own #{own.rand(2**128).to_s(16)}"
    ticks.puts "1.bytes #{second.bytes(16).unpack1("H*")}"
    ticks.puts "1.shuffle #{(1..40).to_a.shuffle.join}"
  end
  sleep 0.002
end
