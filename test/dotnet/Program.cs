// Takes values from .NET's generators, and gives new ones to whoever reads
// /tmp/values. With an argument it keeps them busy instead, and writes what it gets to
// /tmp/ticks: each line is a generator, a value and the tick it was made in, see app.js.
using System.Security.Cryptography;

static string Key()
{
    using var key = ECDsa.Create(ECCurve.NamedCurves.nistP256);
    return Convert.ToHexString(key.ExportParameters(true).D!);
}

if (args.Length > 0)
{
    using var ticks = new StreamWriter(new FileStream("/tmp/ticks", FileMode.Append, FileAccess.Write, FileShare.ReadWrite));
    void Busy(string name, Func<long, string> work) => new Thread(() =>
    {
        for (long tick = 0; ; tick++)
        {
            var begins = $"{name}.begins {DateTimeOffset.UtcNow.ToUnixTimeMilliseconds()} {tick}\n";
            lock (ticks) { ticks.Write(begins); ticks.Flush(); }
            var said = work(tick);
            lock (ticks) { ticks.Write(said); ticks.Flush(); }
            Thread.Sleep(2);
        }
    }).Start();
    for (int i = 0; i < 3; i++)
    {
        var name = "thread" + i;
        Busy(name, (tick) => $"{name}.bytes {Convert.ToHexString(RandomNumberGenerator.GetBytes(16))} {tick}\n{name}.Guid {Guid.NewGuid()} {tick}\n");
    }
    Busy("keys", (tick) => $"keys.ecKey {Key()} {tick}\n");
    // Here is work for the collector, and what it must not lose.
    var all = new Dictionary<int, byte[]>();
    Busy("data", (tick) =>
    {
        for (int n = 0; n < 200; n++) { var some = new byte[64]; Random.Shared.NextBytes(some.AsSpan(0, 32)); SHA256.HashData(some.AsSpan(0, 32), some.AsSpan(32)); all[Random.Shared.Next(20000)] = some; }
        if (tick % 50 != 0) return "";
        return $"data.data {(all.Values.All((one) => SHA256.HashData(one.AsSpan(0, 32)).AsSpan().SequenceEqual(one.AsSpan(32))) ? "whole" : "broken")} {tick}\n";
    });
    Thread.Sleep(Timeout.Infinite);
}

var own = new Random();
for (; ; Thread.Sleep(100))
{
    using var to = new StreamWriter(new FileStream("/tmp/values", FileMode.Open, FileAccess.Write, FileShare.ReadWrite)); // waits for a reader
    to.WriteLine($$"""{"RandomNumberGenerator":"{{Convert.ToHexString(RandomNumberGenerator.GetBytes(16))}}","EC private key":"{{Key()}}","Guid.NewGuid":"{{Guid.NewGuid()}}","new Random()":"{{own.NextInt64()}}","Random.Shared":"{{Random.Shared.NextInt64()}}"}""");
}
