// Takes values from the generators of Rust's libraries. It gives new ones to whoever
// reads /tmp/values. With the argument "ticks" it keeps each generator busy in a
// thread of its own, which writes all it gets round and round into a ring in its
// memory, and now and then a value to /tmp/ticks. /tmp/rings has where they are.
use std::fs::{File, OpenOptions};
use std::io::Write;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

type Fill = Box<dyn FnMut(&mut [u8])>;
type Maker = (&'static str, usize, fn() -> Fill); // its name, how many bytes to take at a time in a ring, and one of it

macro_rules! of {
    ($name:literal, $size:literal, $traits:path, $one:expr) => {
        ($name, $size, || {
            use $traits;
            let mut one = $one;
            Box::new(move |to: &mut [u8]| match $size {
                4 => to.chunks_mut(4).for_each(|to| to.copy_from_slice(&one.next_u32().to_le_bytes())),
                8 => to.chunks_mut(8).for_each(|to| to.copy_from_slice(&one.next_u64().to_le_bytes())),
                _ => one.fill_bytes(to),
            })
        })
    };
}

fn copied() -> Vec<Maker> {
    let mut all: Vec<Maker> = vec![
        of!("rand 0.7", 8, rand07::RngCore, rand07::thread_rng()),
        of!("rand 0.8", 4, rand08::RngCore, rand08::thread_rng()),
        of!("StdRng 0.7", 16, rand07::RngCore, <rand07::rngs::StdRng as rand07::SeedableRng>::from_entropy()),
        of!("StdRng 0.8", 1000, rand08::RngCore, <rand08::rngs::StdRng as rand08::SeedableRng>::from_entropy()),
    ];
    #[cfg(feature = "new")]
    all.append(&mut vec![
        of!("rand 0.9", 1000, rand09::RngCore, rand09::rng()),
        of!("rand 0.10", 40, rand010::Rng, rand010::rng()),
        of!("rand 0.10 words", 4, rand010::Rng, rand010::rng()),
        of!("StdRng 0.9", 8, rand09::RngCore, <rand09::rngs::StdRng as rand09::SeedableRng>::from_os_rng()),
        of!("StdRng 0.10", 1000, rand010::Rng, <rand010::rngs::StdRng as rand010::SeedableRng>::from_rng(&mut rand010::rng())),
        of!("ChaCha20Rng", 16, rand09::RngCore, <chacha09::ChaCha20Rng as rand09::SeedableRng>::from_os_rng()),
        of!("ChaCha8Rng", 4, rand09::RngCore, <chacha09::ChaCha8Rng as rand09::SeedableRng>::from_os_rng()),
    ]);
    all
}

#[cfg(feature = "new")]
fn own() -> Vec<(&'static str, String)> {
    let mut lc = [0u8; 16];
    aws_lc_rs::rand::fill(&mut lc).unwrap();
    let mut ring = [0u8; 16];
    ring::rand::SecureRandom::fill(&ring::rand::SystemRandom::new(), &mut ring).unwrap();
    vec![("uuid v4", uuid::Uuid::new_v4().to_string()), ("uuid v7", uuid::Uuid::now_v7().to_string()), ("aws-lc-rs", hex(&lc)), ("ring", hex(&ring))]
}
#[cfg(not(feature = "new"))]
fn own() -> Vec<(&'static str, String)> {
    vec![]
}

fn hex(b: &[u8]) -> String {
    b.iter().map(|v| format!("{v:02x}")).collect()
}

const SIZE: usize = 1 << 20;

fn busy(name: &str, size: usize, mut fill: Fill, mut ticks: File) {
    let ring = Box::leak(vec![0u64; 1 + SIZE / 8].into_boxed_slice()).as_mut_ptr();
    let next = unsafe { &*(ring as *const AtomicUsize) }; // where it writes next
    let bytes = unsafe { std::slice::from_raw_parts_mut(ring.add(1) as *mut u8, SIZE) };
    writeln!(OpenOptions::new().append(true).create(true).open("/tmp/rings").unwrap(), "{:x}", ring as usize).unwrap();
    let mut at = 0;
    for turn in 0u64.. {
        for _ in 0..8192 / size {
            fill(&mut bytes[at..at + size]);
            at = if at + 2 * size > SIZE { 0 } else { at + size };
            next.store(at, Ordering::Release);
        }
        if turn % 64 == 0 { // each line is a generator, a value and the tick it was made in: see app.js
            let me = name.replace([' ', '.'], "-");
            let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_millis();
            ticks.write_all(format!("{me}.begins {now} {turn}\n").as_bytes()).unwrap();
            let mut value = [0; 16];
            fill(&mut value);
            ticks.write_all(format!("{me}.value {} {turn}\n", hex(&value)).as_bytes()).unwrap();
        }
        thread::sleep(Duration::from_micros(50 + turn * 7 % 100));
    }
}

fn main() {
    if std::env::args().nth(1).as_deref() == Some("ticks") {
        let all: Vec<_> = copied().into_iter().map(|(name, size, make)| {
            let ticks = OpenOptions::new().append(true).create(true).open("/tmp/ticks").unwrap();
            thread::spawn(move || busy(name, size, make(), ticks))
        }).collect();
        all.into_iter().for_each(|one| one.join().unwrap());
    }
    std::process::Command::new("mkfifo").arg("/tmp/values").status().unwrap();
    let mut makers: Vec<_> = copied().into_iter().map(|(name, _, make)| (name, make())).collect();
    #[cfg(feature = "play")]
    let mut small = <rand09::rngs::SmallRng as rand09::SeedableRng>::from_os_rng();
    loop {
        // Those that are made now give nothing before somebody asks.
        let unused: Vec<_> = copied().into_iter().filter(|(name, ..)| name.starts_with("StdRng")).map(|(name, _, make)| (name, make())).collect();
        let mut to = OpenOptions::new().write(true).open("/tmp/values").unwrap(); // waits for a reader
        let mut value = [0; 16];
        let mut all: Vec<(String, String)> = own().into_iter().map(|(name, value)| (name.to_string(), value)).collect();
        for (name, fill) in makers.iter_mut() {
            fill(&mut value);
            all.push((name.to_string(), hex(&value)));
        }
        for (name, mut fill) in unused {
            fill(&mut value);
            all.push((format!("first of {name}"), hex(&value)));
        }
        #[cfg(feature = "play")]
        {
            all.push(("fastrand".to_string(), format!("{:016x}", fastrand::u64(..))));
            all.push(("SmallRng".to_string(), format!("{:016x}", rand09::RngCore::next_u64(&mut small))));
        }
        let all: Vec<_> = all.iter().map(|(name, value)| format!("\"{name}\":\"{value}\"")).collect();
        writeln!(to, "{{{}}}", all.join(",")).unwrap();
        drop(to);
        thread::sleep(Duration::from_millis(100)); // so that a reader gets the values of one time
    }
}
