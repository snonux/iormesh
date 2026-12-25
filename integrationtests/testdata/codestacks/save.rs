// The Rust program of TestCodeStacks; see save.c.
use std::{env, fs, io, path::Path, process, thread, time::Duration};

struct Store;

impl Store {
    #[inline(never)]
    fn save_order(&self, path: &str) -> io::Result<()> {
        let file = fs::File::create(path)?; // the open
        file.set_len(4)
    }
}

#[inline(never)]
fn handle(store: &Store, path: &str) {
    store.save_order(path).unwrap(); // the call
}

fn main() {
    let startup = env::var("IORMESH_WORKLOAD_STARTUP_FILE").unwrap();
    println!("{}", process::id());
    while !Path::new(&startup).exists() {
        thread::sleep(Duration::from_millis(100));
    }
    for _ in 0..50 {
        handle(&Store, &env::args().last().unwrap());
        thread::sleep(Duration::from_millis(100));
    }
}
