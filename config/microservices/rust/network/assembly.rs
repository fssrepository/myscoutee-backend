use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, localization, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        domain::operator::service::operator_registry::ensure_indexes(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let labels = localization::controller::caches(db).await?;
    domain::operator::service::operator_report_delivery::start(db.real.clone(), labels[0].clone());
    domain::operator::service::operator_global_identity::start(
        db.real.clone(),
        db.demo.clone(),
        labels.clone(),
    );
    let routes = axum::Router::new().merge(
        domain::operator::controller::operator_registry::routes(login.clone(), labels.clone()),
    );
    Ok((
        routes.merge(product::domain::operator::transport::routes(db)?),
        None,
    ))
}
