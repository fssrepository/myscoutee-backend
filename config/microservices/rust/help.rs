use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::help,
};
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    let documents = domain::help::config::documents();
    let routes = help::transport::routes(db, documents).await?;
    Ok((routes, None))
}
