use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, localization, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    use domain::affinity::service::{affinity_recompute_task, rating_indexes};
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        domain::affinity::service::admin_affinity_graph_layout::ensure_indexes(database).await?;
        affinity_recompute_task::ensure_indexes(database).await?;
        rating_indexes::initialize(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let registries = notifications::service::scheduled_jobs(db, true);
    common::config::mongo::admin_projection_signal_outbox::start_producer(
        db,
        &registries,
        "affinity",
    )
    .await?;
    let labels = localization::transport::caches()?;
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::affinity::service::admin_affinity_graph_layout_worker::start(
            registry.clone(),
            labels[usize::from(registry.demo)].clone(),
        );
        domain::affinity::service::affinity_recompute_worker::start(
            stream,
            registry.clone(),
            login.clone(),
            labels[usize::from(registry.demo)].clone(),
        );
    }
    let routes = axum::Router::new().merge(domain::affinity::controller::routes(login.clone()));
    Ok((
        routes.merge(product::domain::affinity::transport::routes(db)?),
        None,
    ))
}
