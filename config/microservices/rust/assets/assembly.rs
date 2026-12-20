use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, chat, media, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    common::delivery::lifecycle::ensure_index(&db.real, "assets").await?;
    if !db.shared {
        common::delivery::lifecycle::ensure_index(&db.demo, "assets").await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let chat_state =
        chat::controller::chats::ChatState::client(&login, domain::chat::config::presentation());
    let registries = notifications::service::scheduled_jobs(db, true);
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::assets::service::asset_lifecycle_work::watch(
            stream,
            registry.db.clone(),
            login.clone(),
            registry.demo,
        );
    }
    let store = media::S3Store::from_env()?.map(std::sync::Arc::new);
    let retries = common::delivery::OutboundRetryWorker::new()?;
    let deletions =
        media::service::start_deletion_workers(&registries, store.clone(), true).await?;
    for worker in &deletions {
        let stream = if worker.registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::community::service::community_document_deletion_work::watch(
            stream,
            worker.processor.clone(),
        );
        domain::media::service::media_deletion::register_retries(&retries, stream, worker).await?;
    }
    let routes = axum::Router::new()
        .merge(domain::assets::controller::routes(login.clone()))
        .merge(media::controller::routes(
            login.clone(),
            chat_state.clone(),
            Some(domain::access::security::media_policy_facts::resource_media),
            store,
        ));
    Ok((
        routes.merge(product::domain::assets::transport::routes(db)?),
        None,
    ))
}
