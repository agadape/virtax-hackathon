# Keeps Ruby's generators busy and writes what they give: see programs.sh.
ticks = File.open("/tmp/ticks", "a")
ticks.sync = true
own = Random.new
second = Random.new
(0..).each do |tick|
  ticks.puts "ruby.begins #{(Time.now.to_f * 1000).to_i} #{tick}"
  20.times do
    ticks.puts "ruby.rand #{rand(2**128).to_s(16)} #{tick}"
    ticks.puts "ruby.own #{own.rand(2**128).to_s(16)} #{tick}"
    ticks.puts "ruby.bytes #{second.bytes(16).unpack1("H*")} #{tick}"
    ticks.puts "ruby.shuffle #{(1..40).to_a.shuffle.join} #{tick}"
  end
  sleep 0.002
end
